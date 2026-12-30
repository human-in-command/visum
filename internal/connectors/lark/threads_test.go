package lark

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const incrementalCursor = `{"lk:oc_1":{"ts":"2026-01-15T09:00:00Z","vus":["lk:oc_1/om_seen","lk:oc_1/om_root"],` +
	`"plancher":"2026-01-15T08:00:00Z","relu_le":"2026-01-15T09:05:00Z"}}`

func textItem(id, threadID, at string) map[string]any {
	created, err := time.Parse(time.RFC3339, at)
	if err != nil {
		panic(err)
	}
	item := map[string]any{
		"message_id":  id,
		"msg_type":    "text",
		"create_time": strconv.FormatInt(created.UnixMilli(), 10),
		"sender":      map[string]any{"id": "ou_other", "sender_type": "user"},
		"body":        map[string]any{"content": `{"text":"` + id + `"}`},
	}
	if threadID != "" {
		item["thread_id"] = threadID
	}
	return item
}

func editedItem(id, at, editedAt string) map[string]any {
	item := textItem(id, "", at)
	edited, err := time.Parse(time.RFC3339, editedAt)
	if err != nil {
		panic(err)
	}
	item["updated"] = true
	item["update_time"] = strconv.FormatInt(edited.UnixMilli(), 10)
	return item
}

func pageOf(items ...map[string]any) *http.Response {
	return jsonResponse(http.StatusOK, map[string]any{
		"code": 0, "data": map[string]any{"items": items, "has_more": false},
	})
}

func morePages(items ...map[string]any) *http.Response {
	return jsonResponse(http.StatusOK, map[string]any{
		"code": 0, "data": map[string]any{"items": items, "has_more": true, "page_token": "again"},
	})
}

type fakeLark struct {
	containers map[string]func() *http.Response
	threads    []url.Values
}

func (f *fakeLark) RoundTrip(req *http.Request) (*http.Response, error) {
	query := req.URL.Query()
	switch req.URL.Path {
	case userInfoPath:
		return jsonResponse(http.StatusOK, map[string]any{
			"code": 0, "data": map[string]any{"name": "Camille", "open_id": "ou_owner_1"},
		}), nil
	case chatsPath:
		return pageOf(map[string]any{"chat_id": "oc_1", "name": "Chat 1"}), nil
	case chatsPath + "/oc_1":
		return jsonResponse(http.StatusOK, map[string]any{
			"code": 0, "data": map[string]any{"chat_id": "oc_1", "chat_mode": "group"},
		}), nil
	case messagesPath:
		if query.Get("container_id_type") == "thread" {
			f.threads = append(f.threads, query)
		}
		if answer, ok := f.containers[query.Get("container_id")]; ok {
			return answer(), nil
		}
	}
	return jsonResponse(http.StatusNotFound, map[string]any{"code": 232001}), nil
}

func openFake(t *testing.T, fake *fakeLark) *Connector {
	t.Helper()
	token := storedToken(time.Hour)
	c, _ := openTestConnector(t, baseSettings(), &token, fake)
	return c
}

func refsOf(messages []core.SourceMessage) []string {
	refs := make([]string, 0, len(messages))
	for _, message := range messages {
		refs = append(refs, strings.TrimPrefix(message.Ref, "lk:oc_1/"))
	}
	return refs
}

func wantRefs(t *testing.T, messages []core.SourceMessage, want ...string) {
	t.Helper()
	if got := refsOf(messages); !slices.Equal(got, want) {
		t.Fatalf("messages: got %v, want %v", got, want)
	}
}

func wantThreadQueries(t *testing.T, queries []url.Values, want ...string) {
	t.Helper()
	got := make([]string, 0, len(queries))
	for _, query := range queries {
		got = append(got, query.Get("container_id"))
		if query.Has("start_time") || query.Has("end_time") {
			t.Fatalf("a thread query must carry no time window: %v", query)
		}
		if query.Get("page_size") != "50" {
			t.Fatalf("thread page size: %v", query)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("thread queries: got %v, want %v", got, want)
	}
}

func threadedChat() *fakeLark {
	return &fakeLark{containers: map[string]func() *http.Response{
		"oc_1": func() *http.Response {
			return pageOf(
				textItem("om_shared", "omt_1", "2026-01-15T09:20:00Z"),
				textItem("om_broken", "omt_bad", "2026-01-15T09:15:00Z"),
				textItem("om_root", "omt_1", "2026-01-15T08:30:00Z"),
			)
		},
		"omt_1": func() *http.Response {
			return pageOf(
				textItem("om_reply", "omt_1", "2026-01-15T09:30:00Z"),
				textItem("om_shared", "omt_1", "2026-01-15T09:20:00Z"),
				textItem("om_root", "omt_1", "2026-01-15T08:30:00Z"),
				textItem("om_early", "omt_1", "2026-01-15T07:00:00Z"),
			)
		},
		"omt_bad": func() *http.Response {
			return jsonResponse(http.StatusForbidden, map[string]any{"code": 230073})
		},
	}}
}

func collectAfter(t *testing.T, fake *fakeLark, cursor string) core.Collection {
	t.Helper()
	request := core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)}
	if cursor != "" {
		request.Cursors = core.ConnectorCursors{"chats": json.RawMessage(cursor)}
	}
	collected, err := openFake(t, fake).Collect(context.Background(), request)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	return collected
}

func TestCollectMergesThreadReplies(t *testing.T) {
	fake := threadedChat()
	collected := collectAfter(t, fake, incrementalCursor)
	wantRefs(t, collected.Messages, "om_broken", "om_shared", "om_reply")
	wantThreadQueries(t, fake.threads, "omt_1", "omt_bad")
	if len(collected.Warnings) != 1 || !strings.Contains(collected.Warnings[0], "oc_1 thread omt_bad") {
		t.Fatalf("expected one warning naming the failed thread, got %v", collected.Warnings)
	}
	var cursors map[string]chatCursor
	if err := json.Unmarshal(collected.Cursors["chats"], &cursors); err != nil {
		t.Fatalf("cursors: %v", err)
	}
	seen := cursors["lk:oc_1"].Seen
	if !slices.Contains(seen, "lk:oc_1/om_reply") || slices.Contains(seen, "lk:oc_1/om_early") {
		t.Fatalf("the cursor keeps the replies of the window only: %v", seen)
	}
}

func TestReadChatMergesThreadReplies(t *testing.T) {
	fake := threadedChat()
	c := openFake(t, fake)
	read, err := c.ReadChat(context.Background(), core.ChatQuery{Ref: "lk:oc_1", After: "2026-01-15T08:00:00Z"})
	if err != nil {
		t.Fatalf("ReadChat: %v", err)
	}
	wantRefs(t, read, "om_root", "om_broken", "om_shared", "om_reply")
	wantThreadQueries(t, fake.threads, "omt_1", "omt_bad")

	latest, err := c.ReadChat(context.Background(), core.ChatQuery{Ref: "lk:oc_1", Limit: 2})
	if err != nil {
		t.Fatalf("ReadChat with a limit: %v", err)
	}
	wantRefs(t, latest, "om_shared", "om_reply")
}

func TestPageHistoryChatMergesThreadReplies(t *testing.T) {
	fake := threadedChat()
	page, err := openFake(t, fake).PageHistoryChat(context.Background(), "lk:oc_1", "", "2026-01-15T09:25:00Z")
	if err != nil {
		t.Fatalf("PageHistoryChat: %v", err)
	}
	wantRefs(t, page.Messages, "om_early", "om_root", "om_broken", "om_shared", "om_reply")
	wantThreadQueries(t, fake.threads, "omt_1", "omt_bad")
	if page.Oldest != "2026-01-15T08:30:00Z" {
		t.Fatalf("the resume point follows the chat, never its threads: %q", page.Oldest)
	}
}

func TestThreadPagesAreBounded(t *testing.T) {
	fake := threadedChat()
	fake.containers["omt_1"] = func() *http.Response {
		return morePages(textItem("om_reply", "omt_1", "2026-01-15T09:30:00Z"))
	}
	fake.containers["omt_bad"] = func() *http.Response { return pageOf() }
	collected := collectAfter(t, fake, "")
	if len(fake.threads) != maxThreadPages+1 {
		t.Fatalf("expected %d thread queries, got %d", maxThreadPages+1, len(fake.threads))
	}
	wantRefs(t, collected.Messages, "om_root", "om_broken", "om_shared", "om_reply")
	if len(collected.Warnings) != 1 || !strings.Contains(collected.Warnings[0], "omt_1: stopped after 5 pages") {
		t.Fatalf("expected one truncation warning, got %v", collected.Warnings)
	}
}

func TestGlobalThreadErrorStopsEveryRead(t *testing.T) {
	calls := map[string]func(*Connector) error{
		"collect": func(c *Connector) error {
			_, err := c.Collect(context.Background(), core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
			return err
		},
		"read": func(c *Connector) error {
			_, err := c.ReadChat(context.Background(), core.ChatQuery{Ref: "lk:oc_1"})
			return err
		},
		"history": func(c *Connector) error {
			_, err := c.PageHistoryChat(context.Background(), "lk:oc_1", "", "")
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			fake := threadedChat()
			fake.containers["omt_1"] = func() *http.Response {
				return jsonResponse(http.StatusOK, map[string]any{"code": larkCodeRateLimit})
			}
			err := call(openFake(t, fake))
			var failure *core.ConnectorError
			if !errors.As(err, &failure) || failure.Code != core.CodeRateLimited {
				t.Fatalf("expected %s, got %v", core.CodeRateLimited, err)
			}
			wantThreadQueries(t, fake.threads, "omt_1")
		})
	}
}

func TestCollectWarnsWhenTheChatListIsCut(t *testing.T) {
	token := storedToken(time.Hour)
	fake := threadedChat()
	lists := 0
	c, _ := openTestConnector(t, baseSettings(), &token, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != chatsPath {
			return fake.RoundTrip(req)
		}
		lists++
		return morePages(map[string]any{"chat_id": "oc_1", "name": "Chat 1"}), nil
	}))
	fake.containers["oc_1"] = func() *http.Response { return pageOf(textItem("om_1", "", "2026-01-15T09:00:00Z")) }
	collected, err := c.Collect(context.Background(), core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if lists != 20 {
		t.Fatalf("expected 20 pages of chats, got %d", lists)
	}
	if len(collected.Warnings) != 1 || !strings.Contains(collected.Warnings[0], "chat list stopped after 20 pages") {
		t.Fatalf("expected the truncation warning, got %v", collected.Warnings)
	}
	wantRefs(t, collected.Messages, "om_1")
}

func TestCollectKeepsMessagesEditedSinceTheLastRead(t *testing.T) {
	const withoutReread = `{"lk:oc_1":{"ts":"2026-01-15T09:00:00Z","vus":["lk:oc_1/om_seen"],"plancher":"2026-01-15T08:00:00Z"}}`
	cases := []struct {
		name, cursor string
		item         map[string]any
		want         []string
	}{
		{"edited after the last read", incrementalCursor, editedItem("om_seen", "2026-01-15T08:30:00Z", "2026-01-15T09:10:00Z"), []string{"om_seen"}},
		{"edited before the last read", incrementalCursor, editedItem("om_seen", "2026-01-15T08:30:00Z", "2026-01-15T09:02:00Z"), []string{}},
		{"never edited", incrementalCursor, textItem("om_seen", "", "2026-01-15T08:30:00Z"), []string{}},
		{"edited after the cursor without a read date", withoutReread, editedItem("om_seen", "2026-01-15T08:30:00Z", "2026-01-15T09:02:00Z"), []string{"om_seen"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeLark{containers: map[string]func() *http.Response{
				"oc_1": func() *http.Response { return pageOf(tc.item) },
			}}
			wantRefs(t, collectAfter(t, fake, tc.cursor).Messages, tc.want...)
		})
	}
}
