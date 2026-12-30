// JMAP incremental collection via Email/changes and Email/query fallback.
package jmap

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const (
	maxSeenRefs         = 500
	defaultCollectLimit = 25
	maxCollectLimit     = 100
	maxExpiredPages     = 10
	maxExpiredEmails    = 250
	recentUpdateWindow  = 7 * 24 * time.Hour
	mailGapChannel      = "mails"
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
	ownerAddrs, err := c.requireOwnerAddresses(ctx)
	if err != nil {
		return core.Collection{}, err
	}

	limit := clampLimit(request.MailLimit, defaultCollectLimit, maxCollectLimit)
	seenRefs := decodeStringCursor(request.Cursors["mails_vus"])
	resume := parseResumeCursor(request.Cursors["mails_reprise"])
	initial := resume.EmailState == "" || resume.AccountID != sess.MailAccountID

	seenSet := toRefSet(seenRefs)
	batch, err := c.fetchCollectEmails(ctx, sess, resume, seenSet, limit, &out)
	if err != nil {
		return core.Collection{}, err
	}

	intake := mailIntake{
		ownerAddrs:  ownerAddrs,
		roles:       mailboxRolesMap(mailboxes),
		touched:     batch.touched,
		recentSince: core.ToUTCISO(c.passNow(request.Now).Add(-recentUpdateWindow)),
		seenSet:     seenSet,
		seenRefs:    seenRefs,
		junkRefs:    decodeStringCursor(request.Cursors["mails_indesirables"]),
		channels:    map[string]core.SourceChannel{},
		out:         &out,
	}
	for _, em := range batch.emails {
		intake.take(em)
	}

	finalizeCollection(&out, intake.channels)
	if err := writeCollectCursors(out.Cursors, sess.MailAccountID, batch.state, intake.seenRefs, intake.junkRefs); err != nil {
		return core.Collection{}, err
	}
	if initial {
		out.FirstPass = true
		out.InitialSections = append(out.InitialSections, "mails")
	}
	return out, nil
}

func (c *Connector) passNow(rawNow string) time.Time {
	if parsed, err := core.ParseUTC(rawNow); err == nil {
		return parsed
	}
	return c.env.Clock.Now()
}

type mailIntake struct {
	ownerAddrs  []string
	roles       map[string]string
	touched     map[string]bool
	recentSince string
	seenSet     map[string]bool
	seenRefs    []string
	junkRefs    []string
	channels    map[string]core.SourceChannel
	out         *core.Collection
}

func (in *mailIntake) take(em jmapEmail) {
	if em.Keywords["$draft"] {
		return
	}
	ref := messageRef(em.ID)
	if hasRole(em.MailboxIDs, in.roles, "junk") {
		if !slices.Contains(in.junkRefs, ref) {
			in.junkRefs = append(in.junkRefs, ref)
		}
		return
	}
	if in.seenSet[ref] {
		in.addReadState(em)
		return
	}
	if in.touched[em.ID] && !in.newlyArrived(em) {
		return
	}
	msg := normalizeEmail(em, in.ownerAddrs, in.roles)
	in.out.Messages = append(in.out.Messages, msg)
	if _, exists := in.channels[msg.ChannelRef]; !exists {
		in.channels[msg.ChannelRef] = core.SourceChannel{
			Ref:   msg.ChannelRef,
			Type:  core.ChannelMail,
			Title: msg.Subject,
		}
	}
	in.addReadState(em)
	in.seenSet[ref] = true
	in.seenRefs = append(in.seenRefs, ref)
}

func (in *mailIntake) addReadState(em jmapEmail) {
	read := em.Keywords["$seen"]
	in.out.ReadStates = append(in.out.ReadStates, core.SourceReadState{
		ChannelRef: channelRef(em.ThreadID, em.ID),
		Unread:     !read,
		MessageRef: messageRef(em.ID),
		Read:       &read,
	})
}

func (in *mailIntake) newlyArrived(em jmapEmail) bool {
	if !hasRole(em.MailboxIDs, in.roles, "inbox") && !hasRole(em.MailboxIDs, in.roles, "sent") {
		return false
	}
	return slices.Contains(in.junkRefs, messageRef(em.ID)) || normalizeTimestamp(em.ReceivedAt) >= in.recentSince
}

type mailBatch struct {
	emails  []jmapEmail
	touched map[string]bool
	state   string
}

func (c *Connector) fetchCollectEmails(
	ctx context.Context,
	sess sessionInfo,
	resume resumeCursor,
	seenSet map[string]bool,
	limit int,
	out *core.Collection,
) (mailBatch, error) {
	if resume.AccountID != sess.MailAccountID || resume.EmailState == "" {
		page, err := c.queryAndGetEmails(ctx, sess, nil, 0, limit)
		return mailBatch{emails: page.emails, state: page.state}, err
	}
	batch, err := c.fetchEmailChanges(ctx, sess, resume.EmailState, limit)
	if !errors.Is(err, errCannotCalculateChanges) {
		return batch, err
	}
	out.Warnings = append(out.Warnings, c.tr.M("msg.jmap.changes_expired"))
	return c.fetchBackToSeen(ctx, sess, seenSet, limit, out)
}

func (c *Connector) fetchBackToSeen(
	ctx context.Context,
	sess sessionInfo,
	seenSet map[string]bool,
	limit int,
	out *core.Collection,
) (mailBatch, error) {
	var batch mailBatch
	position := 0
	for pages := 0; pages < maxExpiredPages && position < maxExpiredEmails; pages++ {
		page, err := c.queryAndGetEmails(ctx, sess, nil, position, limit)
		if err != nil {
			return mailBatch{}, err
		}
		if pages == 0 {
			batch.state = page.state
		}
		batch.emails = append(batch.emails, page.emails...)
		if page.last || slices.ContainsFunc(page.ids, func(id string) bool { return seenSet[messageRef(id)] }) {
			return batch, nil
		}
		position += len(page.ids)
	}
	out.Gaps = append(out.Gaps, core.CollectionGap{
		Channel: mailGapChannel,
		To:      oldestReceivedAt(batch.emails),
		Reason:  core.GapPageLimit,
	})
	return batch, nil
}

func oldestReceivedAt(emails []jmapEmail) string {
	oldest := ""
	for _, em := range emails {
		at := normalizeTimestamp(em.ReceivedAt)
		if at != "" && (oldest == "" || at < oldest) {
			oldest = at
		}
	}
	return oldest
}

func (c *Connector) fetchEmailChanges(
	ctx context.Context,
	sess sessionInfo,
	sinceState string,
	limit int,
) (mailBatch, error) {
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
		return mailBatch{}, err
	}
	var changes struct {
		NewState string   `json:"newState"`
		Created  []string `json:"created"`
		Updated  []string `json:"updated"`
	}
	if len(results) == 0 || json.Unmarshal(results[0].Data, &changes) != nil {
		return mailBatch{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "unreadable Email/changes response"}
	}
	ids := make([]string, 0, len(changes.Created)+len(changes.Updated))
	touched := map[string]bool{}
	for i, id := range slices.Concat(changes.Created, changes.Updated) {
		if isValidID(id) && !slices.Contains(ids, id) {
			ids = append(ids, id)
			touched[id] = i >= len(changes.Created)
		}
	}
	emails, _, err := c.getEmailsByIDs(ctx, sess, ids, emailFetchProperties)
	if err != nil {
		return mailBatch{}, err
	}
	return mailBatch{emails: emails, touched: touched, state: changes.NewState}, nil
}

func compareMessages(a, b core.SourceMessage) int {
	return cmp.Or(cmp.Compare(a.ReceivedAt, b.ReceivedAt), cmp.Compare(a.Ref, b.Ref))
}

func finalizeCollection(out *core.Collection, channelsByRef map[string]core.SourceChannel) {
	slices.SortFunc(out.Messages, compareMessages)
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
