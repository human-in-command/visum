// The historical backfill of one Microsoft 365 account (ported from the history half of
// `assistant/connecteurs/m365/connecteur.py`): every chat with its members, the pages of the messages of a chat
// and the pages of the mails, read-only at the source. A resume follows the nextLink the previous page answered,
// or asks Graph to start under the oldest item already read; when Graph refuses the filter, the pages are walked
// again, reading nothing, until that date. Pure here too: what the current collection already covered of a
// source, read from its cursors alone.

package m365

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// The two mail folders of the backfill, and the bounds of its pages.
const (
	historyMailFolderAll  = "recus"   // every folder: what was received //nolint:misspell // folder name shared with Python
	historyMailFolderSent = "envoyes" //nolint:misspell // folder name shared with Python
	historyChatsPages     = 60        // the chat list is cut there
	historyMailTop        = 30        // the mails of one page
)

// historyMailFolder is one mail source of the backfill: the address of its list and the date field that
// orders it.
type historyMailFolder struct {
	path  string
	field string
}

// historyMailFolders are the two mail sources of the backfill.
var historyMailFolders = map[string]historyMailFolder{
	historyMailFolderAll:  {"/me/messages", "receivedDateTime"},
	historyMailFolderSent: {"/me/mailFolders/sentitems/messages", "sentDateTime"},
}

// ListHistoryChats lists every chat of the account with its members, and whether the list was cut
// (`lister_chats_historique`). The notes chat is not in it: Graph does not list it.
func (c *Connector) ListHistoryChats(ctx context.Context) ([]core.HistoryChat, bool, error) {
	owner, err := c.Owner(ctx)
	if err != nil {
		return nil, false, err
	}
	chats, truncated, err := getPages[graphChat](ctx, c.graph,
		"/me/chats?$expand=lastMessagePreview,members&$top=50", historyChatsPages, nil)
	if err != nil {
		return nil, false, err
	}
	out := make([]core.HistoryChat, 0, len(chats))
	for _, chat := range chats {
		preview := ""
		if chat.Last != nil {
			preview = utcISO(chat.Last.CreatedAt)
		}
		out = append(out, core.HistoryChat{Channel: chat.channel(owner), Preview: preview})
	}
	return out, truncated, nil
}

// PageHistoryChat reads one page of the messages of a chat, newest first (`page_messages_chat`): the system
// events and the deleted ones are left out. suite is the nextLink the previous page answered; before is the
// raw date of the oldest message already read, a resume.
func (c *Connector) PageHistoryChat(ctx context.Context, chatRef, suite, before string) (core.HistoryChatPage, error) {
	owner, err := c.Owner(ctx)
	if err != nil {
		return core.HistoryChatPage{}, err
	}
	dateOf := func(m graphChatMessage) string { return m.CreatedAt }
	base := fmt.Sprintf("/me/chats/%s/messages?$top=%d&$orderby=createdDateTime%%20desc", escapeID(chatRef), maxChatLimit)
	raw, next, err := historyPage(ctx, c.graph, base, "createdDateTime", suite, before, dateOf)
	if err != nil {
		return core.HistoryChatPage{}, err
	}
	messages := []core.SourceMessage{}
	for _, m := range raw {
		if m.written() {
			messages = append(messages, m.message(owner, chatRef, ""))
		}
	}
	return core.HistoryChatPage{Messages: messages, Next: next, Oldest: historyOldest(raw, dateOf)}, nil
}

// PageHistoryMails reads one page of one mail folder, newest first, down to the window start (`page_mails`):
// drafts, junk and the deleted ones are left out, and the attachments are not listed — one call per mail would
// be too much. The envoyes folder is everything the account sent: no folder is read for it.
func (c *Connector) PageHistoryMails(ctx context.Context, folder, suite, before, startISO string) (core.HistoryMailPage, error) {
	owner, err := c.Owner(ctx)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	source, known := historyMailFolders[folder]
	if !known {
		return core.HistoryMailPage{}, fmt.Errorf("history mail folder %q is not one of the backfill", folder)
	}
	dateOf := mailDateOf(source.field)
	base := fmt.Sprintf("%s?$top=%d&$orderby=%s%%20desc&$select=%s", source.path, historyMailTop, source.field, mailFields)
	raw, next, err := historyPage(ctx, c.graph, base, source.field, suite, before, dateOf)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	var floor time.Time
	if startISO != "" {
		floor = instant(startISO)
	}
	inWindow, done := []graphMail{}, false
	for _, mail := range raw {
		if !floor.IsZero() && instant(dateOf(mail)).Before(floor) {
			done = true // the page crossed the window start: nothing older is read
			continue
		}
		inWindow = append(inWindow, mail)
	}
	messages, channels := []core.SourceMessage{}, []core.SourceChannel{}
	seen := map[string]bool{}
	add := func(mail graphMail, sent bool) {
		messages = append(messages, mail.message(owner, sent, mailDetails{}))
		if channel := mail.channel(); !seen[channel.Ref] {
			seen[channel.Ref] = true
			channels = append(channels, channel)
		}
	}
	if folder == historyMailFolderSent {
		for _, mail := range inWindow {
			if !mail.Draft {
				add(mail, true)
			}
		}
	} else {
		kept, kerr := c.keep(ctx, inWindow, nil)
		if kerr != nil {
			return core.HistoryMailPage{}, kerr
		}
		for _, mail := range kept {
			add(mail.graphMail, mail.sent)
		}
	}
	if done {
		next = ""
	}
	return core.HistoryMailPage{Messages: messages, Channels: channels, Next: next,
		Oldest: historyOldest(raw, dateOf), Done: done || next == ""}, nil
}

// HistoryCollectionBound is what the current collection already covered of one source (`borne_collecte`), read
// from its cursors alone: seeded says whether the collection ever read the source, bound the UTC ISO date from
// which the source is still the collection's, "" when that is unknown.
func (*Connector) HistoryCollectionBound(cursors core.ConnectorCursors, kind, ref string) (bool, string) {
	if kind == "mails" {
		if _, ok := cursors[cursorSeen]; !ok {
			return false, ""
		}
		resume := mailResume{}
		if raw, ok := cursors[cursorResume]; ok {
			_ = json.Unmarshal(raw, &resume)
		}
		return true, resume.Covered
	}
	known, ok := cursors[cursorChats]
	if !ok {
		return false, ""
	}
	var chats map[string]json.RawMessage
	if err := json.Unmarshal(known, &chats); err != nil {
		return true, ""
	}
	if raw, ok := chats[ref]; ok {
		var cursor chatCursor
		if err := cursor.UnmarshalJSON(raw); err == nil {
			if cursor.gap != nil {
				// above the gap start, the backlog is still the collection's
				return true, cursor.gap.Since
			}
			return true, cursor.at
		}
	}
	return true, startOfHistoryUnknownChat(chats)
}

// startOfHistoryUnknownChat is from when a chat never seen belongs to the collection: an hour before the
// newest message seen in any chat; what is older is history, it was there at the previous pass
// (`seuil_chat_inconnu`). No dated cursor: unknown.
func startOfHistoryUnknownChat(chats map[string]json.RawMessage) string {
	newest := ""
	for _, raw := range chats {
		var cursor chatCursor
		if err := cursor.UnmarshalJSON(raw); err != nil || cursor.at == "" {
			continue
		}
		if newest == "" || instant(cursor.at).After(instant(newest)) {
			newest = cursor.at
		}
	}
	if newest == "" {
		return ""
	}
	return core.ToUTCISO(instant(newest).Add(-time.Hour))
}

// historyPage reads one page of a list: the nextLink the previous page answered, or the list under the raw
// date of the oldest item already read (`_lire_page_historique`). When Graph refuses the filter, the pages are
// walked again from the top, reading nothing, until that date.
func historyPage[T any](ctx context.Context, g *graphClient, base, field, suite, before string,
	dateOf func(T) string) (page []T, next string, err error) {
	if suite != "" {
		return getPage[T](ctx, g, suite, nil)
	}
	if before == "" {
		return getPage[T](ctx, g, base, nil)
	}
	sep := "&"
	if !strings.Contains(base, "?") {
		sep = "?"
	}
	page, next, err = getPage[T](ctx, g, base+sep+"$filter="+field+"%20le%20"+before, nil)
	if !hasStatus(err, http.StatusBadRequest) {
		return page, next, err
	}
	page, next, err = getPage[T](ctx, g, base, nil)
	for skipped := 0; err == nil && skipped < maxSkippedPages; skipped++ {
		if len(page) == 0 || next == "" || !instant(dateOf(page[len(page)-1])).After(instant(before)) {
			break
		}
		page, next, err = getPage[T](ctx, g, next, nil)
	}
	return page, next, err
}

// historyOldest is the raw date of the last element of a page, "" when it held nothing.
func historyOldest[T any](page []T, dateOf func(T) string) string {
	if len(page) == 0 {
		return ""
	}
	return dateOf(page[len(page)-1])
}

// mailDateOf is the date field of a mail, by the name of the field that orders its list.
func mailDateOf(field string) func(graphMail) string {
	return func(m graphMail) string {
		if field == "sentDateTime" {
			return m.SentAt
		}
		return m.ReceivedAt
	}
}
