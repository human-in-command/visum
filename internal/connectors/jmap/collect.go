// JMAP incremental collection via Email/changes and Email/query fallback.
package jmap

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

const (
	maxSeenRefs         = 500
	defaultCollectLimit = 25
	maxCollectLimit     = 100
)

type resumeCursor struct {
	AccountID  string `json:"account_id"`
	EmailState string `json:"email_state"`
}

func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	cursors := cloneCursors(request.Cursors)
	if _, ok := cursors["v"]; !ok {
		cursors["v"] = json.RawMessage("1")
	}
	out := core.Collection{
		Channels:        []core.SourceChannel{},
		Messages:        []core.SourceMessage{},
		Events:          []core.SourceEvent{},
		Reactions:       []core.SourceReactions{},
		ReadStates:      []core.SourceReadState{},
		Cursors:         cursors,
		InitialSections: []string{},
		FailedSections:  []string{},
		Warnings:        []string{},
	}
	if request.Scope == core.CollectNotes || request.Scope == core.CollectChats {
		return out, nil
	}

	sess, err := c.discoverSession(ctx)
	if err != nil {
		return core.Collection{}, err
	}
	mailboxes, err := c.fetchMailboxes(ctx, sess)
	if err != nil {
		return core.Collection{}, err
	}
	roles := mailboxRolesMap(mailboxes)
	ownerAddrs := c.resolveOwnerAddresses(ctx)

	limit := clampLimit(request.MailLimit, defaultCollectLimit, maxCollectLimit)
	seenRefs := decodeStringCursor(request.Cursors["mails_vus"])
	junkRefs := decodeStringCursor(request.Cursors["mails_indesirables"])
	resume := parseResumeCursor(request.Cursors["mails_reprise"])
	initial := resume.EmailState == "" || resume.AccountID != sess.MailAccountID

	emails, nextState, err := c.fetchCollectEmails(ctx, sess, resume, seenRefs, limit, &out)
	if err != nil {
		return core.Collection{}, err
	}

	seenSet := toRefSet(seenRefs)
	channelsByRef := map[string]core.SourceChannel{}
	seenRefs, junkRefs = ingestCollectedEmails(
		emails, ownerAddrs, roles, initial, seenSet, seenRefs, junkRefs, channelsByRef, &out,
	)

	finalizeCollection(&out, channelsByRef)
	if err := writeCollectCursors(out.Cursors, sess.MailAccountID, nextState, seenRefs, junkRefs); err != nil {
		return core.Collection{}, err
	}
	if initial {
		out.FirstPass = true
		out.InitialSections = append(out.InitialSections, "mails")
	}
	return out, nil
}

func ingestCollectedEmails(
	emails []jmapEmail,
	ownerAddrs []string,
	roles map[string]string,
	initial bool,
	seenSet map[string]bool,
	seenRefs, junkRefs []string,
	channelsByRef map[string]core.SourceChannel,
	out *core.Collection,
) ([]string, []string) {
	for _, em := range emails {
		if em.Keywords["$draft"] {
			continue
		}
		ref := messageRef(em.ID)
		if hasRole(em.MailboxIDs, roles, "junk") {
			if !slices.Contains(junkRefs, ref) {
				junkRefs = append(junkRefs, ref)
			}
			continue
		}
		if !initial && seenSet[ref] {
			continue
		}
		msg := normalizeEmail(em, ownerAddrs, roles)
		out.Messages = append(out.Messages, msg)
		if _, exists := channelsByRef[msg.ChannelRef]; !exists {
			channelsByRef[msg.ChannelRef] = core.SourceChannel{
				Ref:   msg.ChannelRef,
				Type:  core.ChannelMail,
				Title: msg.Subject,
			}
		}
		if msg.Read != nil {
			out.ReadStates = append(out.ReadStates, core.SourceReadState{
				ChannelRef: msg.ChannelRef,
				Unread:     !*msg.Read,
				MessageRef: msg.Ref,
				Read:       msg.Read,
			})
		}
		if !seenSet[ref] {
			seenSet[ref] = true
			seenRefs = append(seenRefs, ref)
		}
	}
	return seenRefs, junkRefs
}

func (c *Connector) fetchCollectEmails(
	ctx context.Context,
	sess sessionInfo,
	resume resumeCursor,
	seenRefs []string,
	limit int,
	out *core.Collection,
) ([]jmapEmail, string, error) {
	if resume.AccountID == sess.MailAccountID && resume.EmailState != "" {
		emails, nextState, err := c.fetchEmailChanges(ctx, sess, resume.EmailState, limit)
		if err == nil {
			return emails, nextState, nil
		}
		if !errors.Is(err, errCannotCalculateChanges) {
			return nil, "", err
		}
		out.Warnings = append(out.Warnings, c.tr.M("msg.jmap.changes_expired"))
	}
	emails, state, err := c.queryAndGetEmails(ctx, sess, nil, limit)
	if err != nil {
		return nil, "", err
	}
	seenSet := toRefSet(seenRefs)
	filtered := make([]jmapEmail, 0, len(emails))
	for _, em := range emails {
		if !seenSet[messageRef(em.ID)] {
			filtered = append(filtered, em)
		}
	}
	return filtered, state, nil
}

func (c *Connector) fetchEmailChanges(
	ctx context.Context,
	sess sessionInfo,
	sinceState string,
	limit int,
) ([]jmapEmail, string, error) {
	results, _, err := c.call(ctx, sess, true, []string{urnCore, urnMail}, []methodCall{
		{
			Name: "Email/changes",
			Args: map[string]any{
				"accountId":  sess.MailAccountID,
				"sinceState": sinceState,
				"maxChanges": limit,
			},
			CallID: "chg0",
		},
	})
	if err != nil {
		return nil, "", err
	}
	var changes struct {
		NewState string   `json:"newState"`
		Created  []string `json:"created"`
		Updated  []string `json:"updated"`
	}
	if len(results) == 0 || json.Unmarshal(results[0].Data, &changes) != nil {
		return nil, "", &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable Email/changes response"}
	}
	ids := make([]string, 0, len(changes.Created)+len(changes.Updated))
	for _, id := range append(changes.Created, changes.Updated...) {
		if isValidID(id) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, changes.NewState, nil
	}
	emails, _, err := c.getEmailsByIDs(ctx, sess, ids, emailFetchProperties)
	if err != nil {
		return nil, "", err
	}
	return emails, changes.NewState, nil
}

func finalizeCollection(out *core.Collection, channelsByRef map[string]core.SourceChannel) {
	slices.SortFunc(out.Messages, func(a, b core.SourceMessage) int {
		if c := cmp.Compare(a.ReceivedAt, b.ReceivedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.Ref, b.Ref)
	})
	for _, ch := range channelsByRef {
		out.Channels = append(out.Channels, ch)
	}
	slices.SortFunc(out.Channels, func(a, b core.SourceChannel) int {
		return cmp.Compare(a.Ref, b.Ref)
	})
}

func writeCollectCursors(
	cursors core.ConnectorCursors,
	accountID, emailState string,
	seenRefs, junkRefs []string,
) error {
	cursors["v"] = json.RawMessage("1")
	if len(seenRefs) > maxSeenRefs {
		seenRefs = seenRefs[len(seenRefs)-maxSeenRefs:]
	}
	if len(junkRefs) > maxSeenRefs {
		junkRefs = junkRefs[len(junkRefs)-maxSeenRefs:]
	}
	if len(seenRefs) > 0 {
		raw, err := json.Marshal(seenRefs)
		if err != nil {
			return err
		}
		cursors["mails_vus"] = raw
	}
	if len(junkRefs) > 0 {
		raw, err := json.Marshal(junkRefs)
		if err != nil {
			return err
		}
		cursors["mails_indesirables"] = raw //nolint:misspell // cursor key shared with core
	}
	if emailState != "" {
		raw, err := json.Marshal(resumeCursor{AccountID: accountID, EmailState: emailState})
		if err != nil {
			return err
		}
		cursors["mails_reprise"] = raw
	}
	return nil
}

func cloneCursors(in core.ConnectorCursors) core.ConnectorCursors {
	out := make(core.ConnectorCursors, len(in))
	for k, v := range in {
		out[k] = slices.Clone(v)
	}
	return out
}

func decodeStringCursor(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var out []string
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

func parseResumeCursor(raw json.RawMessage) resumeCursor {
	if len(raw) == 0 {
		return resumeCursor{}
	}
	var out resumeCursor
	if json.Unmarshal(raw, &out) != nil {
		return resumeCursor{}
	}
	return out
}

func toRefSet(refs []string) map[string]bool {
	out := make(map[string]bool, len(refs))
	for _, r := range refs {
		out[r] = true
	}
	return out
}

func clampLimit(limit, fallback, upper int) int {
	if limit <= 0 {
		limit = fallback
	}
	return min(limit, upper)
}
