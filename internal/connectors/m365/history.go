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

const (
	historyMailFolderAll  = "recus"   // every folder: what was received //nolint:misspell // folder name shared with Python
	historyMailFolderSent = "envoyes" //nolint:misspell // folder name shared with Python
	historyChatsPages     = 60
	historyMailTop        = 30
)

type historyMailFolder struct {
	path  string
	field string
}

var historyMailFolders = map[string]historyMailFolder{
	historyMailFolderAll:  {"/me/messages", "receivedDateTime"},
	historyMailFolderSent: {"/me/mailFolders/sentitems/messages", "sentDateTime"},
}

// The notes chat is not in it: Graph does not list it.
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

// Attachments are not listed: one call per mail would be too much.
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
			done = true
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

// The bound is the UTC ISO date from which the source is still the collection's, "" when that is unknown.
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
				return true, cursor.gap.Since
			}
			return true, cursor.at
		}
	}
	return true, startOfHistoryUnknownChat(chats)
}

// No dated cursor: unknown.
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

func mailDateOf(field string) func(graphMail) string {
	return func(m graphMail) string {
		if field == "sentDateTime" {
			return m.SentAt
		}
		return m.ReceivedAt
	}
}
