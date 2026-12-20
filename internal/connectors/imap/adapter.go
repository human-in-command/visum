// IMAP/SMTP connector adapter core type, capability declaration, rights, owner identity,
// and read-only collection pass.

package imap

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

const (
	maxSeenPerFolder = 500
	maxMIMEMsgBytes  = 20 * 1024 * 1024
)

// Adapter executes read and guarded mail-write operations against an IMAP/SMTP account.
type Adapter struct {
	secrets core.SecretStore
	clock   core.Clock
	tr      *core.Translator
	cfg     config
	opts    adapterOptions
}

var (
	_ core.ConnectorRead          = (*Adapter)(nil)
	_ core.ConnectorWrite         = (*Adapter)(nil)
	_ core.ConnectorMailWrite     = (*Adapter)(nil)
	_ core.ConnectorSendMode      = (*Adapter)(nil)
	_ core.ConnectorConversations = (*Adapter)(nil)
	_ core.ConnectorMailSearch    = (*Adapter)(nil)
	_ core.ConnectorMailFinder    = (*Adapter)(nil)
)

// Capabilities declares what this IMAP/SMTP adapter supports.
func (a *Adapter) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{
		Source:              Name,
		Label:               Label,
		CanRead:             true,
		CanWrite:            true,
		CanSend:             true,
		SupportsPreflight:   true,
		SupportsAttachments: true,
		Drafts:              true,
		BlindCopy:           true,
	}
}

// InternalDomain returns the owner's mail domain when it is not a public webmail domain.
func (a *Adapter) InternalDomain() string {
	return InternalDomain(a.cfg.fromEmail)
}

// Rights reports the connection state and scopes from stored settings without making any network call.
func (a *Adapter) Rights(_ context.Context) (core.ConnectorRights, error) {
	cfg, err := loadConfig(a.secrets, a.tr)
	if err != nil {
		var ce *core.ConnectorError
		if errors.As(err, &ce) && ce.Code == core.CodeAuthRequired {
			return core.ConnectorRights{
				Valid:   false,
				Scopes:  []string{},
				Problem: err.Error(),
			}, nil //nolint:nilerr // auth/config errors are reported in ConnectorRights.Problem without failing Rights (matching auth.droits)
		}
		return core.ConnectorRights{}, err
	}
	scopes := []string{"imap:read", "imap:drafts"}
	if cfg.sendMode == sendModeDirect {
		scopes = append(scopes, "smtp:send")
	}
	return core.ConnectorRights{
		Valid:  true,
		Scopes: scopes,
	}, nil
}

// Owner returns the configured owner mailbox identity without making any network call.
func (a *Adapter) Owner(_ context.Context) (core.SourceAccount, error) {
	return core.SourceAccount{
		Mail:      a.cfg.fromEmail,
		Addresses: []string{a.cfg.fromEmail},
	}, nil
}

// DraftOnly reports whether outbound mail is restricted to drafts (ENVOI != direct).
func (a *Adapter) DraftOnly(_ context.Context) (bool, error) {
	return a.cfg.sendMode != sendModeDirect, nil
}

// Collect fetches new UIDs from the configured IMAP folders in read-only mode without altering \Seen flags.
func (a *Adapter) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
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
	if request.Scope == core.CollectNotes || request.Scope == core.CollectTeams {
		return out, nil
	}

	top := request.MailLimit
	if top <= 0 {
		top = 25
	}
	top = min(max(top, 1), 100)

	seenRaw, hasCursor := request.Cursors["mails_vus"]
	initial := !hasCursor
	var seenRefs []string
	if hasCursor && len(seenRaw) > 0 {
		if err := json.Unmarshal(seenRaw, &seenRefs); err != nil {
			seenRefs = nil
			initial = true
		}
	}

	folders := []string{a.cfg.imapFolder}
	if a.cfg.imapSent != "" && a.cfg.imapSent != a.cfg.imapFolder {
		folders = append(folders, a.cfg.imapSent)
	}

	cli, err := openIMAP(ctx, a.cfg, a.opts, a.tr)
	if err != nil {
		return core.Collection{}, err
	}
	defer cli.logout(ctx)

	channelsByRef := map[string]core.SourceChannel{}
	var messages []core.SourceMessage
	var newSeen []string
	failedFolders := 0

	for _, folder := range folders {
		version, err := cli.examine(ctx, folder)
		if err != nil {
			if errors.Is(err, errFolderInaccessible) {
				failedFolders++
				out.Warnings = append(out.Warnings, a.tr.T("msg.imap_connecteur.collect_folder_inaccessible", core.StringParam("folder", folder))) //nolint:misspell // catalogue key shared with Python
				newSeen = append(newSeen, refsForFolder(seenRefs, folder)...)
				continue
			}
			return core.Collection{}, err
		}
		uids, err := cli.uidSearch(ctx, rawArg("ALL"))
		if err != nil {
			return core.Collection{}, err
		}
		known, renumbered := KnownUIDs(seenRefs, folder, version)
		if renumbered {
			out.Warnings = append(out.Warnings, a.tr.T("msg.imap_connecteur.folder_renumbered", core.StringParam("folder", folder))) //nolint:misspell // catalogue key shared with Python
		}
		toRead, floor := UIDsToRead(uids, known, initial, top)
		prefix := VersionedFolder(folder, version)
		var readUIDs []int

		for _, uid := range toRead {
			ref := prefix + ":" + strconv.Itoa(uid)
			raw, fetchErr := cli.uidFetchRFC822(ctx, strconv.Itoa(uid))
			if fetchErr != nil {
				if errors.Is(fetchErr, errUIDStale) {
					out.Warnings = append(out.Warnings, fmt.Sprintf("imap %s: %s", ref, a.tr.T("msg.imap_connecteur.uid_stale"))) //nolint:misspell // catalogue key shared with Python
					continue
				}
				return core.Collection{}, fetchErr
			}
			msg, parseErr := ParseMessage(ref, raw, []string{a.cfg.fromEmail}, a.clock.Now())
			if parseErr != nil {
				out.Warnings = append(out.Warnings, fmt.Sprintf("imap %s: unreadable message", ref))
				continue
			}
			readUIDs = append(readUIDs, uid)
			messages = append(messages, msg)
			if _, exists := channelsByRef[msg.ChannelRef]; !exists {
				channelsByRef[msg.ChannelRef] = buildMailChannel(msg)
			}
		}
		for _, u := range NextSeenUIDs(known, readUIDs, floor, maxSeenPerFolder) {
			newSeen = append(newSeen, prefix+":"+strconv.Itoa(u))
		}
	}

	slices.SortFunc(messages, func(x, y core.SourceMessage) int {
		return cmp.Compare(x.ReceivedAt, y.ReceivedAt)
	})
	channels := make([]core.SourceChannel, 0, len(channelsByRef))
	for _, ch := range channelsByRef {
		channels = append(channels, ch)
	}
	slices.SortFunc(channels, func(x, y core.SourceChannel) int {
		return cmp.Compare(x.Ref, y.Ref)
	})

	encodedSeen, err := json.Marshal(newSeen)
	if err != nil {
		return core.Collection{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "encode IMAP cursor"}
	}
	out.Channels = channels
	out.Messages = messages
	out.Cursors["v"] = json.RawMessage("1")
	out.Cursors["mails_vus"] = encodedSeen
	if initial {
		out.FirstPass = true
		out.InitialSections = append(out.InitialSections, "mails")
	}
	if failedFolders == len(folders) && len(folders) > 0 {
		out.FailedSections = append(out.FailedSections, "mails")
	}
	return out, nil
}

func cloneCursors(src core.ConnectorCursors) core.ConnectorCursors {
	out := make(core.ConnectorCursors, len(src)+2)
	for k, v := range src {
		out[k] = slices.Clone(v)
	}
	return out
}

func refsForFolder(refs []string, folder string) []string {
	var kept []string
	for _, ref := range refs {
		prefix, _ := SplitRef(ref, "")
		d, _ := SplitFolderVersion(prefix)
		if d == folder {
			kept = append(kept, ref)
		}
	}
	return kept
}

func buildMailChannel(msg core.SourceMessage) core.SourceChannel {
	var members []core.SourcePerson
	if msg.Author.Mail != "" {
		members = append(members, core.SourcePerson{Name: msg.Author.Name, Mail: msg.Author.Mail})
	}
	for _, rcpt := range msg.Recipients {
		members = append(members, core.SourcePerson{Name: rcpt.Name, Mail: rcpt.Mail})
	}
	title := msg.Subject
	if title == "" {
		title = "(no subject)"
	}
	return core.SourceChannel{
		Ref:     msg.ChannelRef,
		Type:    core.ChannelMail,
		Title:   title,
		Members: members,
	}
}
