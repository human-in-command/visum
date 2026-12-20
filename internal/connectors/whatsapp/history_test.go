// Offline unit tests of the historical backfill of the WhatsApp adapter: the chat list, the pages of messages read by
// offset, the collection bound of a chat and the refusals. The transport is an in-memory stub: no network, no database.

package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func openHistory(t *testing.T, stub stubRoundTripper) *Connector {
	t.Helper()
	c, err := openWithTransport(t, baseSettings(), stub, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func chatsAnswer(data []map[string]any, total int) *http.Response {
	return jsonHTTPResponse(200, map[string]any{"results": map[string]any{
		"data":       data,
		"pagination": map[string]any{"total": total},
	}})
}

func historyMessage(id, at, text string) map[string]any {
	return map[string]any{
		"id": id, "chat_jid": testNadiaJID, "sender_jid": testNadiaJID,
		"content": text, "timestamp": at,
	}
}

func TestWhatsAppHistoryListsChatsOwnerFirst(t *testing.T) {
	chats := []map[string]any{
		{"jid": testNadiaJID, "name": "Nadia Essai", "last_message_time": "2026-01-15T09:00:00Z"},
		{"jid": testGroupJID, "name": "Family"},
		{"jid": "status@broadcast", "name": "Status"},
	}
	calls := 0
	c := openHistory(t, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path != "/chats" {
			return nil, errors.New("unexpected path " + req.URL.Path)
		}
		return chatsAnswer(chats, len(chats)), nil
	}))
	out, truncated, err := c.ListHistoryChats(context.Background())
	if err != nil || truncated {
		t.Fatalf("list: truncated=%v err=%v", truncated, err)
	}
	if calls != 1 || len(out) != 2 {
		t.Fatalf("want 2 chats from one call, got %d chats in %d calls", len(out), calls)
	}
	nadia := out[0].Channel
	if nadia.Ref != "wa:"+testNadiaJID || nadia.Type != core.ChannelTypeChat1a1 {
		t.Fatalf("1:1 chat: %+v", nadia)
	}
	if len(nadia.Members) == 0 || nadia.Members[0].MessagingID != "wa:"+testOwnerJID {
		t.Fatalf("the owner must come first among the members: %+v", nadia.Members)
	}
	if out[0].Preview != "2026-01-15T09:00:00Z" {
		t.Fatalf("preview = %q", out[0].Preview)
	}
	if out[1].Channel.Ref != "wa:"+testGroupJID {
		t.Fatalf("second chat = %q, want the group", out[1].Channel.Ref)
	}
}

func TestWhatsAppHistoryChatListIsCut(t *testing.T) {
	calls := 0
	c := openHistory(t, stubRoundTripper(func(*http.Request) (*http.Response, error) {
		calls++
		return chatsAnswer([]map[string]any{{"jid": testNadiaJID}}, 1000), nil
	}))
	_, truncated, err := c.ListHistoryChats(context.Background())
	if err != nil || !truncated {
		t.Fatalf("a list past the page bound must be cut: truncated=%v err=%v", truncated, err)
	}
	if calls != historyChatPages {
		t.Fatalf("calls = %d, want the page bound %d", calls, historyChatPages)
	}
}

func TestWhatsAppHistoryPageReadsByOffset(t *testing.T) {
	var offsets []string
	path := "/chat/" + wire.QuotePath(testNadiaJID) + "/messages"
	c := openHistory(t, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.EscapedPath() != path {
			return nil, errors.New("unexpected path " + req.URL.EscapedPath())
		}
		offsets = append(offsets, req.URL.Query().Get("offset"))
		return jsonHTTPResponse(200, map[string]any{"results": map[string]any{
			"data": []map[string]any{
				historyMessage("M2", "2026-01-15T10:00:00Z", "Two"),
				{"id": "CALL", "chat_jid": testNadiaJID, "media_type": "call", "timestamp": "2026-01-15T09:30:00Z"},
				historyMessage("M1", "2026-01-15T09:00:00Z", "One"),
			},
			"pagination": map[string]any{"total": 5},
		}}), nil
	}))
	ctx := context.Background()
	first, err := c.PageHistoryChat(ctx, "wa:"+testNadiaJID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Messages) != 2 || first.Messages[0].Ref != "wa:M2" || first.Messages[1].Ref != "wa:M1" {
		t.Fatalf("messages kept in the bridge order, without the call log: %+v", first.Messages)
	}
	if first.Next != "off:3" || first.Oldest != "2026-01-15T09:00:00Z" {
		t.Fatalf("next = %q, oldest = %q", first.Next, first.Oldest)
	}
	resumed, err := c.PageHistoryChat(ctx, "wa:"+testNadiaJID, first.Next, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(offsets) != 2 || offsets[0] != "0" || offsets[1] != "3" {
		t.Fatalf("offsets = %v, want the resume to start at 3", offsets)
	}
	if resumed.Next != "" {
		t.Fatalf("the page reaching the total must end the chat, next = %q", resumed.Next)
	}
}

func TestWhatsAppHistoryPageRefusals(t *testing.T) {
	calls := 0
	c := openHistory(t, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path == "/chat/"+testGroupJID+"/messages" {
			return textHTTPResponse(200, "<html>not a list</html>", nil), nil
		}
		return jsonHTTPResponse(500, map[string]any{"ok": false}), nil
	}))
	ctx := context.Background()
	if _, err := c.PageHistoryChat(ctx, "", "", ""); err == nil || calls != 0 {
		t.Fatalf("an empty reference is refused without a call: err=%v calls=%d", err, calls)
	}
	if _, err := c.PageHistoryChat(ctx, "wa:"+testNadiaJID, "", ""); err == nil {
		t.Fatal("a failing page must fail the read, not come back empty")
	}
	if _, err := c.PageHistoryChat(ctx, "wa:"+testGroupJID, "", ""); err == nil {
		t.Fatal("an unreadable answer must fail the read, not come back empty")
	}
}

func TestWhatsAppHistoryCollectionBound(t *testing.T) {
	c := openHistory(t, stubRoundTripper(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("no call expected")
	}))
	known := core.ConnectorCursors{
		"chats": json.RawMessage(`{"wa:` + testNadiaJID + `":{"ts":"2026-01-15T08:00:00Z"}}`),
	}
	cases := []struct {
		name    string
		cursors core.ConnectorCursors
		kind    string
		ref     string
		seeded  bool
		bound   string
	}{
		{"no chats cursor", core.ConnectorCursors{}, "chat", "wa:" + testNadiaJID, false, ""},
		{"mail source", known, "mails", "", false, ""},
		{"known chat", known, "chat", "wa:" + testNadiaJID, true, "2026-01-15T08:00:00Z"},
		{"unknown chat, one hour before the latest", known, "chat", "wa:" + testGroupJID, true, "2026-01-15T07:00:00Z"},
		{"empty chats map", core.ConnectorCursors{"chats": json.RawMessage(`{}`)}, "chat", "wa:" + testGroupJID, true, ""},
	}
	for _, tc := range cases {
		seeded, bound := c.HistoryCollectionBound(tc.cursors, tc.kind, tc.ref)
		if seeded != tc.seeded || bound != tc.bound {
			t.Errorf("%s: got (%v, %q), want (%v, %q)", tc.name, seeded, bound, tc.seeded, tc.bound)
		}
	}
}

func TestWhatsAppHistoryOffsetAndPageEnd(t *testing.T) {
	for suite, want := range map[string]int{"": 0, "off:7": 7, "9": 9, "off:-3": 0, "off:x": 0} {
		if got := offsetFromSuite(suite); got != want {
			t.Errorf("offsetFromSuite(%q) = %d, want %d", suite, got, want)
		}
	}
	if pageEnds(nil, defaultPageSize, 0, defaultPageSize) {
		t.Error("a full page with no total goes on")
	}
	if !pageEnds(nil, 3, 0, defaultPageSize) {
		t.Error("a short page ends the list")
	}
	total := 5
	pag := &listPagination{Total: &total}
	if !pageEnds(pag, 2, 3, defaultPageSize) {
		t.Error("offset 3 and 2 items reach the total of 5")
	}
	if pageEnds(pag, 2, 0, defaultPageSize) {
		t.Error("offset 0 and 2 items leave 3 to read")
	}
}
