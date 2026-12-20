// The historical backfill of the WhatsApp (GOWA) adapter (`lister_chats_historique`, `page_messages_chat` and the
// bound of the collection in `assistant/connecteurs/whatsapp/connecteur.py`): every chat with its members, one page of
// the messages of a chat, and the bound of a chat that the collection already covers. Read-only at the source. The
// bridge pages by offset only, so the offset of a page is the resume cursor, and the date bound of a resume is not
// used, as in the reference.

package whatsapp

import (
	"bytes"
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// historyChatPages bounds the chat list of the backfill: past it, the list is cut and the cut is told.
const historyChatPages = 20

// ListHistoryChats lists every chat of the account, archived ones included, each with its members, the owner first
// (`lister_chats_historique`). The second answer tells that the list was cut at the page bound.
func (c *Connector) ListHistoryChats(ctx context.Context) ([]core.HistoryChat, bool, error) {
	owner, hasOwner := c.settings.ownerMember()
	seen := map[string]bool{}
	out := []core.HistoryChat{}
	offset := 0
	for page := 0; page < historyChatPages; page++ {
		items, pag, err := c.historyPage(ctx, "/chats", offset, defaultPageSize)
		if err != nil {
			return nil, false, err
		}
		if len(items) == 0 {
			return out, false, nil
		}
		for _, raw := range items {
			if chat, ok := historyChat(raw, seen, owner, hasOwner); ok {
				out = append(out, chat)
			}
		}
		start := offset
		offset += len(items)
		if pageEnds(pag, len(items), start, defaultPageSize) {
			return out, false, nil
		}
	}
	return out, true, nil
}

// historyChat turns one listed chat into a history chat, the owner first among its members. A chat ignored, repeated
// or unreadable is left out.
func historyChat(raw map[string]any, seen map[string]bool, owner core.SourcePerson, hasOwner bool) (core.HistoryChat, bool) {
	jid := normalizeJID(wire.String(wire.FirstField(raw, "jid", "chat_jid", "id")))
	if jid == "" || isIgnoredJID(jid) || seen[jid] {
		return core.HistoryChat{}, false
	}
	seen[jid] = true
	channel, ok := parseChannel(raw, nil)
	if !ok {
		return core.HistoryChat{}, false
	}
	if hasOwner {
		channel.Members = wire.MergePeople([]core.SourcePerson{owner}, channel.Members)
	}
	preview := parseInstantISO(wire.FirstField(raw, "last_message_time", "last_message_timestamp", "updated_at", "timestamp"))
	return core.HistoryChat{Channel: channel, Preview: preview}, true
}

// PageHistoryChat reads one page of the messages of a chat, newest first (`page_messages_chat`). The page is read by
// offset: suite is the offset the previous page answered (`off:<N>`), and before is not used. A call log or an
// unreadable message is left out of the messages; the bridge answers in its own order.
func (c *Connector) PageHistoryChat(ctx context.Context, chatRef, suite, _ string) (core.HistoryChatPage, error) {
	jid, ok := parseJIDFromRef(chatRef, c.settings.defaultCountryCode)
	if !ok {
		return core.HistoryChatPage{}, c.invalidTarget(chatRef)
	}
	if isIgnoredJID(jid) {
		return core.HistoryChatPage{}, nil
	}
	offset := offsetFromSuite(suite)
	items, pag, err := c.historyPage(ctx, "/chat/"+wire.QuotePath(jid)+"/messages", offset, defaultPageSize)
	if err != nil {
		return core.HistoryChatPage{}, err
	}
	messages := []core.SourceMessage{}
	for _, raw := range items {
		if msg, ok := parseMessage(raw, jid); ok {
			messages = append(messages, msg)
		}
	}
	next := ""
	if len(items) > 0 && !pageEnds(pag, len(items), offset, defaultPageSize) {
		next = "off:" + strconv.Itoa(offset+len(items))
	}
	return core.HistoryChatPage{Messages: messages, Next: next, Oldest: oldestReceived(items)}, nil
}

// HistoryCollectionBound is the bound of a chat that the collection already covers: seeded when the collection ever
// read the chats, and the UTC ISO date from which the chat is still the collection's. A chat the collection never read takes
// the bound of the chats it knows, one hour before the latest of them. The bridge has no mail, so a mail source has no
// bound.
func (*Connector) HistoryCollectionBound(cursors core.ConnectorCursors, kind, ref string) (bool, string) {
	if kind != "chat" {
		return false, ""
	}
	prev, initial := wire.ParseChatCursors[chatCursor](cursors, normalizeJID)
	if initial {
		return false, ""
	}
	if cur, ok := prev[normalizeJID(ref)]; ok && cur.TS != "" {
		return true, cur.TS
	}
	times := make([]string, 0, len(prev))
	for _, cur := range prev {
		times = append(times, cur.TS)
	}
	return true, wire.UnknownChatThreshold(times, nil)
}

// historyPage reads one page of a list of the bridge at offset: its items, and its pagination when it announced one.
// An answer that cannot be read is an error, never an empty page.
func (c *Connector) historyPage(
	ctx context.Context, apiPath string, offset, pageSize int,
) ([]map[string]any, *listPagination, error) {
	params := url.Values{}
	params.Set("limit", strconv.Itoa(pageSize))
	params.Set("offset", strconv.Itoa(offset))
	req, resp, err := c.doGetJSON(ctx, apiPath, params, 0)
	if err != nil {
		return nil, nil, err
	}
	if len(bytes.TrimSpace(resp.Body)) > 0 {
		if _, ok := wire.DecodeJSON(resp.Body); !ok {
			return nil, nil, c.client.UnreadableReply(req, resp.Status)
		}
	}
	items, pag := extractResults(resp.Body)
	return items, pag, nil
}

// pageEnds says whether a list read from offset ends with the page of n items: the announced total is reached, or,
// with no total, the page came back shorter than its limit (the limit of the bridge when it tells it).
func pageEnds(pag *listPagination, n, offset, pageSize int) bool {
	if pag != nil && pag.Total != nil && *pag.Total >= 0 {
		return offset+n >= *pag.Total
	}
	limit := pageSize
	if pag != nil && pag.Limit != nil && *pag.Limit > 0 {
		limit = *pag.Limit
	}
	return n < limit
}

// offsetFromSuite decodes the resume cursor of a page, `off:<N>` or the bare N. An unreadable or negative cursor
// starts from the first page.
func offsetFromSuite(suite string) int {
	s := strings.TrimPrefix(strings.TrimSpace(suite), "off:")
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// oldestReceived is the raw date of the oldest item of a page, "" when none has a readable date. Its date is read the
// way the message is, so a page that keeps nothing still moves the resume.
func oldestReceived(items []map[string]any) string {
	oldest := ""
	for _, raw := range items {
		at := parseInstantISO(wire.FirstField(raw, "timestamp", "created_at", "time", "date"))
		if at != "" && (oldest == "" || at < oldest) {
			oldest = at
		}
	}
	return oldest
}
