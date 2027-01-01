package slack

import (
	"context"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestListHistoryChatsSkipsArchivedAndNamesDirectMessages(t *testing.T) {
	routes := map[string]fakeAnswer{
		"auth.test": okAnswer(testOwnerUser),
		"users.conversations": okAnswer(`{"ok":true,"channels":[` +
			`{"id":"C_1","name":"project","is_channel":true},` +
			`{"id":"C_9","name":"old","is_channel":true,"is_archived":true},` +
			`{"id":"D_1","is_im":true,"user":"U_ALEX"},` +
			`{"id":"X_1","name":"unknown"}],` +
			`"response_metadata":{"next_cursor":""}}`),
		"users.info?user=U_ALEX": okAnswer(testAlexUser),
	}
	c, err := openWithFake(t, "", &fakeSlack{routes: routes})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	chats, truncated, err := c.ListHistoryChats(context.Background())
	if err != nil {
		t.Fatalf("ListHistoryChats: %v", err)
	}
	if truncated || len(chats) != 2 {
		t.Fatalf("chats=%d truncated=%v", len(chats), truncated)
	}
	if chats[0].Channel.Ref != "sl:C_1" || chats[0].Channel.Type != core.ChannelTypeTeam {
		t.Fatalf("first chat = %+v", chats[0].Channel)
	}
	if chats[1].Channel.Ref != "sl:D_1" || chats[1].Channel.Type != core.ChannelTypeChat1a1 || chats[1].Channel.Title != "Alex Test" {
		t.Fatalf("direct message = %+v", chats[1].Channel)
	}
}

func TestPageHistoryChatFollowsTheCursorAndTheDate(t *testing.T) {
	page := `{"ok":true,"messages":[` + testThreadMsg + `],"has_more":true,"response_metadata":{"next_cursor":"bmV4dA=="}}`
	routes := map[string]fakeAnswer{
		"auth.test":              okAnswer(testOwnerUser),
		"conversations.info":     okAnswer(`{"ok":true,"channel":{"id":"C_1","name":"project","is_channel":true}}`),
		"conversations.history":  okAnswer(page),
		"users.info?user=U_ALEX": okAnswer(testAlexUser),
	}
	fake := &fakeSlack{routes: routes}
	c, err := openWithFake(t, "", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	first, err := c.PageHistoryChat(context.Background(), "sl:C_1", "", "2026-01-15T08:10:00Z")
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if first.Next != "bmV4dA==" || len(first.Messages) != 1 {
		t.Fatalf("first page = %+v", first)
	}
	if got := fake.queries["conversations.history"][0].Get("latest"); got != "1768464600.999999" {
		t.Fatalf("latest = %q", got)
	}
	wantOldest := core.ToUTCISO(time.Unix(1768464000, 100000).UTC())
	if first.Oldest != wantOldest {
		t.Fatalf("oldest = %q, want %q", first.Oldest, wantOldest)
	}

	second, err := c.PageHistoryChat(context.Background(), "sl:C_1", "bmV4dA==", "2026-01-15T08:10:00Z")
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if second.Next != "bmV4dA==" {
		t.Fatalf("second page next = %q", second.Next)
	}
	query := fake.queries["conversations.history"][1]
	if query.Get("cursor") != "bmV4dA==" || query.Get("latest") != "" {
		t.Fatalf("a cursor replaces the date: %v", query)
	}
}

func TestPageHistoryChatEndsWithoutANextCursor(t *testing.T) {
	routes := map[string]fakeAnswer{
		"auth.test":             okAnswer(testOwnerUser),
		"conversations.info":    okAnswer(`{"ok":true,"channel":{"id":"C_1","is_channel":true}}`),
		"conversations.history": okAnswer(historyBody()),
	}
	c, err := openWithFake(t, "", &fakeSlack{routes: routes})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	page, err := c.PageHistoryChat(context.Background(), "sl:C_1", "", "")
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if page.Next != "" || page.Oldest != "" || len(page.Messages) != 0 {
		t.Fatalf("an empty page ends the history: %+v", page)
	}
}

func TestPageHistoryChatRefusesForeignTargetsWithoutCalling(t *testing.T) {
	fake := &fakeSlack{}
	c, err := openWithFake(t, "", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := c.PageHistoryChat(context.Background(), "mm:C_1", "", ""); err == nil {
		t.Fatal("a foreign reference is refused")
	}
	if len(fake.calls) != 0 {
		t.Fatalf("a refused target makes no call, got %v", fake.calls)
	}
}
