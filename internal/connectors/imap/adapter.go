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

// Format renders the adapter without any of its configuration or secret store, for every fmt verb.
func (a *Adapter) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprint(f, "imap.Adapter{redacted}")
}

// String and GoString keep logging helpers that bypass fmt.Formatter masked too.
func (a *Adapter) String() string { return "imap.Adapter{redacted}" }

// GoString implements fmt.GoStringer.
func (a *Adapter) GoString() string { return a.String() }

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
		Marks:               []core.MarkKind{core.MarkFlag},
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
	if request.Scope == core.CollectNotes || request.Scope == core.CollectChats {
		return out, nil
	}
	top := min(max(defaultMailTop(request.MailLimit), 1), 100)
	seenRefs, initial := parseSeenCursor(request.Cursors)
	folders := a.collectFolders()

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
		msgs, seen, failed, folderErr := a.collectFolder(ctx, cli, folder, seenRefs, initial, top, &out, channelsByRef)
		if folderErr != nil {
			return core.Collection{}, folderErr
		}
		if failed {
			failedFolders++
		}
		messages = append(messages, msgs...)
		newSeen = append(newSeen, seen...)
	}

	sortCollectionResults(&out, messages, channelsByRef)
	encodedSeen, err := json.Marshal(newSeen)
	if err != nil {
		return core.Collection{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "encode IMAP cursor"}
	}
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

func defaultMailTop(limit int) int {
	if limit <= 0 {
		return 25
	}
	return limit
}

func parseSeenCursor(cursors core.ConnectorCursors) ([]string, bool) {
	seenRaw, hasCursor := cursors["mails_vus"]
	if !hasCursor {
		return nil, true
	}
	if len(seenRaw) == 0 {
		return nil, false
	}
	var seenRefs []string
	if err := json.Unmarshal(seenRaw, &seenRefs); err != nil {
		return nil, true
	}
	return seenRefs, false
}

func (a *Adapter) collectFolders() []string {
	folders := []string{a.cfg.imapFolder}
	if a.cfg.imapSent != "" && a.cfg.imapSent != a.cfg.imapFolder {
		folders = append(folders, a.cfg.imapSent)
	}
	return folders
}

func (a *Adapter) collectFolder(
	ctx context.Context,
	cli *imapClient,
	folder string,
	seenRefs []string,
	initial bool,
	top int,
	out *core.Collection,
	channelsByRef map[string]core.SourceChannel,
) ([]core.SourceMessage, []string, bool, error) {
	warnings := &out.Warnings
	version, err := cli.examine(ctx, folder)
	if err != nil {
		if errors.Is(err, errFolderInaccessible) {
			*warnings = append(*warnings, a.tr.T("msg.imap_connecteur.collect_folder_inaccessible", core.StringParam("folder", folder))) //nolint:misspell // catalogue key shared with Python
			return nil, refsForFolder(seenRefs, folder), true, nil
		}
		return nil, nil, false, err
	}
	uids, err := cli.uidSearch(ctx, rawArg("ALL"))
	if err != nil {
		return nil, nil, false, err
	}
	known, renumbered := KnownUIDs(seenRefs, folder, version)
	if renumbered {
		*warnings = append(*warnings, a.tr.T("msg.imap_connecteur.folder_renumbered", core.StringParam("folder", folder))) //nolint:misspell // catalogue key shared with Python
		// the folder is read again from its newest UID: what arrived since the last pass is skipped, a gap (#766)
		out.Gaps = append(out.Gaps, renumberedGap(folder))
	}
	toRead, floor := UIDsToRead(uids, known, initial, top)
	prefix := VersionedFolder(folder, version)
	msgs, readUIDs, err := a.fetchFolderMessages(ctx, cli, prefix, toRead, warnings, channelsByRef)
	if err != nil {
		return nil, nil, false, err
	}
	nextUIDs := NextSeenUIDs(known, readUIDs, floor, maxSeenPerFolder)
	seen := make([]string, len(nextUIDs))
	for i, u := range nextUIDs {
		seen[i] = prefix + ":" + strconv.Itoa(u)
	}
	return msgs, seen, false, nil
}

func (a *Adapter) fetchFolderMessages(
	ctx context.Context,
	cli *imapClient,
	prefix string,
	toRead []int,
	warnings *[]string,
	channelsByRef map[string]core.SourceChannel,
) ([]core.SourceMessage, []int, error) {
	var messages []core.SourceMessage
	var readUIDs []int
	for _, uid := range toRead {
		ref := prefix + ":" + strconv.Itoa(uid)
		raw, flags, fetchErr := cli.uidFetchMail(ctx, strconv.Itoa(uid))
		if fetchErr != nil {
			if errors.Is(fetchErr, errUIDStale) {
				*warnings = append(*warnings, fmt.Sprintf("imap %s: %s", ref, a.tr.T("msg.imap_connecteur.uid_stale"))) //nolint:misspell // catalogue key shared with Python
				continue
			}
			return nil, nil, fetchErr
		}
		msg, parseErr := ParseMessage(ref, raw, flags, []string{a.cfg.fromEmail}, a.cfg.authServID, a.clock.Now())
		if parseErr != nil {
			*warnings = append(*warnings, fmt.Sprintf("imap %s: unreadable message", ref))
			continue
		}
		readUIDs = append(readUIDs, uid)
		messages = append(messages, msg)
		if _, exists := channelsByRef[msg.ChannelRef]; !exists {
			channelsByRef[msg.ChannelRef] = buildMailChannel(msg)
		}
	}
	return messages, readUIDs, nil
}

func sortCollectionResults(out *core.Collection, messages []core.SourceMessage, channelsByRef map[string]core.SourceChannel) {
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
	out.Channels = channels
	out.Messages = messages
}

// renumberedGap is the window a renumbered folder skipped: since its cursor last moved, up to this pass. The connector
// knows neither bound: the store completes both.
func renumberedGap(folder string) core.CollectionGap {
	return core.CollectionGap{Channel: folder, Reason: core.GapUIDValidityReset}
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
