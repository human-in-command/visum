package gmessages

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func passChat(id, at string, unread bool) map[string]any {
	return map[string]any{"id": id, "last_message_id": "m-" + id, "last_message_timestamp": at, "unread": unread}
}

func passCursor(id, at, rereadAt string) chatCursor {
	read := false
	return chatCursor{TS: at, LastID: "m-" + id, Unread: &read, RereadAt: rereadAt}
}

func TestPassStopsAtTheFirstPageThatEndsOnKnownGround(t *testing.T) {
	const at = "2026-01-15T09:00:00Z"
	prev := map[string]chatCursor{"a": passCursor("a", at, "")}
	page := func(changedBelow bool, items ...map[string]any) listPage {
		return listPage{items: items, changedBelow: changedBelow}
	}
	pinned := passChat("a", at, false)
	pinned["pinned"] = true
	for _, tc := range []struct {
		name  string
		page  listPage
		floor string
		stop  bool
	}{
		{name: "unchanged tail, bridge 0.1.0", page: page(false, passChat("a", at, false)), stop: true},
		{name: "a change lies below", page: page(true, passChat("a", at, false))},
		{name: "new message", page: page(false, passChat("a", "2026-01-15T09:05:00Z", false))},
		{name: "read state moved", page: page(false, passChat("a", at, true))},
		{name: "unknown conversation", page: page(false, passChat("z", at, false))},
		{name: "owed conversation lower", page: page(false, passChat("a", at, false)), floor: "2026-01-15T08:00:00Z"},
		{name: "owed conversation above", page: page(false, passChat("a", at, false)), floor: "2026-01-15T10:00:00Z", stop: true},
		{name: "a pinned one says nothing", page: page(false, pinned)},
	} {
		if got := reachedKnown(tc.page, prev, tc.floor); got != tc.stop {
			t.Errorf("%s: stop = %v, want %v", tc.name, got, tc.stop)
		}
	}
}

func TestFullListIsRare(t *testing.T) {
	const now = "2026-01-15T10:00:00Z"
	at := func(value string) core.ConnectorCursors {
		return core.ConnectorCursors{fullListKey: json.RawMessage(`"` + value + `"`)}
	}
	for _, tc := range []struct {
		cursors core.ConnectorCursors
		due     bool
	}{
		{cursors: core.ConnectorCursors{}, due: true},
		{cursors: at("2026-01-15T09:00:00Z"), due: true},
		{cursors: at("2026-01-15T09:00:01Z"), due: false},
		{cursors: at("2026-01-16T09:00:00Z"), due: true},
	} {
		if got := fullListDue(now, tc.cursors); got != tc.due {
			t.Errorf("%s: due = %v, want %v", tc.cursors[fullListKey], got, tc.due)
		}
	}
}

func TestCollectPagesOnlyAsFarAsNeeded(t *testing.T) {
	const at, now = "2026-01-15T09:00:00Z", "2026-01-15T10:00:00Z"
	pages, changedBelow := 0, false
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.EscapedPath() != "/chats" {
			return jsonResponse(200, listBody(nil, false, "")), nil
		}
		pages++
		id := "a"
		if req.URL.Query().Get("cursor") != "" {
			id = "b"
		}
		return jsonResponse(200, map[string]any{"ok": true, "results": map[string]any{
			"data":       []map[string]any{passChat(id, at, false)},
			"pagination": map[string]any{"has_more": id == "a", "next_cursor": "next", "changed_below": changedBelow && id == "a"},
		}}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	cursors, err := json.Marshal(map[string]chatCursor{"gm:a": passCursor("a", at, now), "gm:b": passCursor("b", at, now)})
	if err != nil {
		t.Fatal(err)
	}
	collect := func(fullAt string, want int) {
		t.Helper()
		pages = 0
		col, err := conn.Collect(context.Background(), core.CollectRequest{Now: now, Cursors: core.ConnectorCursors{
			"chats": cursors, fullListKey: json.RawMessage(`"` + fullAt + `"`),
		}})
		if err != nil || pages != want || col.Cursors[fullListKey] == nil {
			t.Fatalf("pages = %d, want %d (%v)", pages, want, err)
		}
	}
	collect("2026-01-15T09:30:00Z", 1)
	collect("2026-01-15T08:00:00Z", 2)
	changedBelow = true
	collect("2026-01-15T09:30:00Z", 2)
}

func TestFullListStampSurvivesTheStoreMerge(t *testing.T) {
	const at, now = "2026-01-15T09:00:00Z", "2026-01-15T10:00:00Z"
	pages, failing := 0, false
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.EscapedPath() != "/chats" {
			if failing {
				return jsonResponse(500, map[string]any{"ok": false}), nil
			}
			return jsonResponse(200, listBody(nil, false, "")), nil
		}
		pages++
		id, next := "a", "next"
		if req.URL.Query().Get("cursor") != "" {
			id, next = "b", ""
		}
		listed := at
		if failing && id == "a" {
			listed = "2026-01-15T09:30:00Z"
		}
		return jsonResponse(200, listBody([]map[string]any{passChat(id, listed, false)}, next != "", next)), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{core.PassKindChats, core.PassKindComplete} {
		stored := core.ConnectorCursors{}
		pass := func(want int) {
			t.Helper()
			pages = 0
			col, err := conn.Collect(context.Background(), core.CollectRequest{Now: now, Cursors: stored})
			if err != nil || pages != want {
				t.Fatalf("%s pass: pages = %d, want %d (%v)", kind, pages, want, err)
			}
			stored = core.MergeCursors(stored, col.Cursors, core.CursorSectionsForPass(kind))
		}
		failing = false
		pass(2)
		pass(1)
		failing = true
		pass(2)
		failing = false
		pass(2)
		pass(1)
	}
}
