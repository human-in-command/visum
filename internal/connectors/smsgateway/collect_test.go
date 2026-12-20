package smsgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestCollectInitialEmptyAndIncremental(t *testing.T) {
	ctx := context.Background()
	var seenQueries []string
	var inbox []map[string]any
	rt := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		seenQueries = append(seenQueries, req.URL.RawQuery)
		if !strings.HasPrefix(req.Header.Get("Authorization"), "Basic ") || req.Header.Get("Accept") != "application/json" {
			t.Fatalf("missing Basic auth or Accept header: %+v", req.Header)
		}
		since := req.URL.Query().Get("from")
		out := []map[string]any{}
		for _, msg := range inbox {
			if since != "" && instantISO(msg["createdAt"]) <= since {
				continue
			}
			out = append(out, msg)
		}
		return jsonResponse(200, out), nil
	})
	conn, err := openWithTransport(t, baseSettings(), rt, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Empty first pass closes bootstrap with chats={}, then the first real SMS runs an incremental pass.
	first, err := conn.Collect(ctx, core.CollectRequest{})
	if err != nil || !first.FirstPass || !slices.Equal(first.InitialSections, []string{"chats"}) || string(first.Cursors["chats"]) != "{}" {
		t.Fatalf("empty bootstrap: %+v %v", first, err)
	}
	inbox = append(inbox, map[string]any{
		"id": "sms-1", "sender": testNadiaTel, "contentPreview": "Hi", "createdAt": "2026-12-10T09:30:00+01:00",
	})
	second, err := conn.Collect(ctx, core.CollectRequest{Cursors: first.Cursors})
	if err != nil || second.FirstPass || len(second.InitialSections) != 0 || len(second.Messages) != 1 {
		t.Fatalf("first message after empty bootstrap: %+v %v", second, err)
	}

	// Third pass uses `from` cursor from the previous pass.
	inbox = append(inbox, map[string]any{
		"id": "sms-2", "sender": testClaireTel, "contentPreview": "Update", "createdAt": "2026-12-10T11:00:00Z",
	})
	third, err := conn.Collect(ctx, core.CollectRequest{Cursors: second.Cursors})
	if err != nil || third.FirstPass || len(third.Messages) != 1 || third.Messages[0].Ref != "sms:sms-2" {
		t.Fatalf("incremental collect: %+v %v", third, err)
	}
	if !strings.Contains(seenQueries[len(seenQueries)-1], "from=2026-12-10T08%3A30%3A00Z") {
		t.Fatalf("expected from cursor in query, got %q", seenQueries[len(seenQueries)-1])
	}

	// Excluded scopes make zero HTTP calls and preserve cursors.
	callsBefore := len(seenQueries)
	for _, scope := range []core.CollectScope{core.CollectWithoutTeams, core.CollectNotes} {
		col, err := conn.Collect(ctx, core.CollectRequest{Scope: scope, Cursors: third.Cursors})
		if err != nil || len(col.Messages) != 0 || string(col.Cursors["depuis"]) != string(third.Cursors["depuis"]) {
			t.Fatalf("scope %q unexpected: %+v %v", scope, col, err)
		}
	}
	if len(seenQueries) != callsBefore {
		t.Fatal("excluded scope must make zero HTTP calls")
	}
}

func TestCollectCorruptedChatCursorAndUnreadableReplies(t *testing.T) {
	ctx := context.Background()
	var gotFrom string
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		gotFrom = req.URL.Query().Get("from")
		return jsonResponse(200, []any{}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}

	// One corrupted entry in `chats` is skipped while valid entries remain and the pass stays incremental.
	corrupt := json.RawMessage(`{"sms:+33639980203":"2026-12-10T08:30:00Z","sms:bad":123,"sms:nil":null}`)
	col, err := conn.Collect(ctx, core.CollectRequest{Cursors: core.ConnectorCursors{"chats": corrupt}})
	if err != nil || col.FirstPass || gotFrom != "2026-12-10T08:30:00Z" {
		t.Fatalf("expected valid cursor preserved without initial fallback: col=%+v from=%q err=%v", col, gotFrom, err)
	}

	// An HTTP 200 unreadable answer is always a ConnectorError, never an empty inbox.
	for name, body := range map[string]string{
		"html":       "<html>login</html>",
		"empty":      "",
		"cut json":   `[{"id":"1"`,
		"no list":    `{"ok":true}`,
		"bad fields": `{"messages":"oops"}`,
	} {
		badConn, _ := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
			return textResponse(200, body, nil), nil
		}), nil)
		_, err := badConn.Collect(ctx, core.CollectRequest{})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
			t.Fatalf("%s: expected CodeExternal error, got %v", name, err)
		}
	}
}

func TestCollectPaginationIsBounded(t *testing.T) {
	ctx := context.Background()
	pages := 0
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		pages++
		batch := make([]map[string]any, pageSize)
		for i := range batch {
			batch[i] = map[string]any{
				"id": "p-" + string(rune('a'+pages)) + "-" + string(rune('a'+i%26)), "sender": testNadiaTel, "createdAt": "2026-12-10T09:00:00Z",
			}
		}
		return jsonResponse(200, batch), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Pass 2 (non-initial) hits maxPages and stops.
	col, err := conn.Collect(ctx, core.CollectRequest{Cursors: core.ConnectorCursors{"chats": json.RawMessage(`{}`)}})
	if err != nil || pages != maxPages || len(col.Messages) != maxPages*pageSize {
		t.Fatalf("expected %d pages (%d msgs), got pages=%d msgs=%d err=%v", maxPages, maxPages*pageSize, pages, len(col.Messages), err)
	}
}
