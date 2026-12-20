// The historical backfill of the Google Messages adapter (`lister_chats_historique`, `page_messages_chat` and the
// bound of the collection in `assistant/connecteurs/gmessages/connecteur.py`): every conversation of the inbox and of
// the archive with its members, one page of the messages of a conversation, and the bound of a conversation that the
// collection already covers.
// Read-only at the source: nothing is marked read at the bridge. The conversations the listing read keep their
// metadata for the pages that follow.

package gmessages

import (
	"context"
	"net/url"
	"strconv"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// historyChatPages bounds the listing of each folder of the backfill: past it, the list is cut and the cut is told.
const historyChatPages = 20

// ListHistoryChats lists the conversations of the inbox and of the archive, each with its members, the owner first
// (`lister_chats_historique`). The second answer tells that a folder was cut.
func (c *Connector) ListHistoryChats(ctx context.Context) ([]core.HistoryChat, bool, error) {
	seen := map[string]bool{}
	out := []core.HistoryChat{}
	truncated := false
	for _, folder := range []string{"inbox", "archive"} {
		raws, cut, err := c.listChats(ctx, folder, historyChatPages)
		if err != nil {
			return nil, false, err
		}
		truncated = truncated || cut
		for _, raw := range raws {
			if chat, ok := c.historyChat(raw, seen); ok {
				out = append(out, chat)
			}
		}
	}
	return out, truncated, nil
}

// historyChat turns one listed conversation into a history chat: its metadata is kept for its pages, the owner phones
// it names are learned, and the owner comes first among its members. An ignored, repeated or unreadable conversation
// is left out.
func (c *Connector) historyChat(raw map[string]any, seen map[string]bool) (core.HistoryChat, bool) {
	if isIgnoredChat(raw) {
		return core.HistoryChat{}, false
	}
	convID := withoutPrefix(raw["id"])
	if convID == "" || seen[convID] {
		return core.HistoryChat{}, false
	}
	seen[convID] = true
	c.rememberHistoryChat(convID, raw)
	reader := c.phones()
	c.owner.learn(reader.ownerPhonesOfChat(raw))
	channel, ok := reader.channel(raw, nil)
	if !ok {
		return core.HistoryChat{}, false
	}
	if owner, has := c.ownerMember(); has {
		channel.Members = reader.mergeMembers([]core.SourcePerson{owner}, channel.Members)
	}
	preview := instantISO(raw["last_message_timestamp"], raw["last_message_timestamp_us"])
	return core.HistoryChat{Channel: channel, Preview: preview}, true
}

// PageHistoryChat reads one page of the messages of a conversation, newest first (`page_messages_chat`). suite is the
// cursor the previous page answered; before is not used, as in the reference. A deleted message is left out.
func (c *Connector) PageHistoryChat(ctx context.Context, chatRef, suite, _ string) (core.HistoryChatPage, error) {
	convID, ok := conversationID(chatRef)
	if !ok {
		return core.HistoryChatPage{}, c.invalidTarget(chatRef)
	}
	meta, err := c.historyMeta(ctx, convID, suite)
	if err != nil {
		return core.HistoryChatPage{}, err
	}
	params := url.Values{"limit": {strconv.Itoa(pageSize)}}
	if suite != "" {
		params.Set("cursor", suite)
	}
	page, err := c.getPage(ctx, "/chats/"+wire.QuotePath(convID)+"/messages", params)
	if err != nil {
		return core.HistoryChatPage{}, err
	}
	reader := c.phones()
	messages := []core.SourceMessage{}
	for _, raw := range page.items {
		if msg, ok := reader.message(raw, meta, convID); ok {
			messages = append(messages, msg)
		}
	}
	next := ""
	if page.hasMore && page.nextCursor != "" {
		next = page.nextCursor
	}
	return core.HistoryChatPage{Messages: messages, Next: next, Oldest: oldestInstant(page.items)}, nil
}

// HistoryCollectionBound is the bound of a conversation that the collection already covers: seeded when the collection
// ever read the conversations, and the UTC ISO date from which the conversation is still the collection's. A conversation
// the collection never read takes the bound of the others, one hour before the latest of them. There is no mail
// source, so a mail source has no bound.
func (*Connector) HistoryCollectionBound(cursors core.ConnectorCursors, kind, ref string) (bool, string) {
	if kind != "chat" {
		return false, ""
	}
	prev, initial := wire.ParseChatCursors[chatCursor](cursors, func(k string) string { return withoutPrefix(k) })
	if initial {
		return false, ""
	}
	if cur, ok := prev[withoutPrefix(ref)]; ok && cur.TS != "" {
		return true, cur.TS
	}
	times := make([]string, 0, len(prev))
	for _, cur := range prev {
		times = append(times, cur.TS)
	}
	return true, wire.UnknownChatThreshold(times, nil)
}

// historyMeta is the metadata a page gives its messages: the conversation the listing read, or, on the first page of a
// conversation the listing never read, one best-effort read of it. A resume reads none, as in the reference.
func (c *Connector) historyMeta(ctx context.Context, convID, suite string) (map[string]any, error) {
	if meta, ok := c.historyChats[convID]; ok {
		return meta, nil
	}
	if suite != "" {
		return nil, nil //nolint:nilnil // no chat context is a valid answer
	}
	meta, err := c.chatMeta(ctx, convID)
	if err != nil {
		return nil, err
	}
	if meta != nil {
		c.rememberHistoryChat(convID, meta)
	}
	return meta, nil
}

// rememberHistoryChat keeps the metadata of a conversation for the pages of the backfill.
func (c *Connector) rememberHistoryChat(convID string, meta map[string]any) {
	if c.historyChats == nil {
		c.historyChats = map[string]map[string]any{}
	}
	c.historyChats[convID] = meta
}

// oldestInstant is the earliest instant of the items of a page, "" when none has a readable one.
func oldestInstant(items []map[string]any) string {
	oldest := ""
	for _, item := range items {
		ts := instantISO(item["timestamp"], item["timestamp_us"])
		if ts != "" && (oldest == "" || ts < oldest) {
			oldest = ts
		}
	}
	return oldest
}
