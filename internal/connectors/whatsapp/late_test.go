package whatsapp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func lateCursor(body string) core.ConnectorCursors {
	return core.ConnectorCursors{"chats": json.RawMessage(`{"wa:` + testNadiaJID + `":` + body + `}`)}
}

func firstRef(col core.Collection) string {
	if len(col.Messages) == 0 {
		return ""
	}
	return col.Messages[0].Ref
}

func TestCollectLateMessagesWithinTheMargin(t *testing.T) {
	col := collectPass(t, pagedChat(t, 12, false), lateCursor(`{"ts":"`+gapMinute(10)+`","plancher":"`+gapMinute(5)+`"}`))
	if len(col.Messages) != 7 || col.Messages[0].ReceivedAt != gapMinute(5) {
		t.Errorf("messages = %d, first = %q", len(col.Messages), firstRef(col))
	}
}

func TestCollectMarginNeverBringsBackThePast(t *testing.T) {
	conn := pagedChat(t, 12, false)
	col := collectPass(t, conn, chatCursorAt(gapMinute(10)))
	if len(col.Messages) != 2 || col.Messages[0].ReceivedAt != gapMinute(10) {
		t.Errorf("right after the upgrade: messages = %d, first = %q", len(col.Messages), firstRef(col))
	}
	if next := collectPass(t, conn, col.Cursors); len(next.Messages) != 0 {
		t.Errorf("next pass: %d messages", len(next.Messages))
	}
	first := collectPass(t, conn, core.ConnectorCursors{})
	if next := collectPass(t, conn, first.Cursors); len(next.Messages) != 0 {
		t.Errorf("right after the first pass: %d messages", len(next.Messages))
	}
}

func TestCollectLoadedMarginIsNoGap(t *testing.T) {
	col := collectPass(t, pagedChat(t, 350, false), lateCursor(`{"ts":"`+gapMinute(100)+`","plancher":"`+gapMinute(0)+`"}`))
	if len(col.Gaps) != 0 || len(col.Warnings) != 0 {
		t.Errorf("gaps = %+v, warnings = %v", col.Gaps, col.Warnings)
	}
	next := collectPass(t, pagedChat(t, 350, false), col.Cursors)
	if len(next.Messages) != 0 {
		t.Errorf("next pass: %d messages", len(next.Messages))
	}
}

func TestCollectUnchangedActiveChatIsRereadOnceAnHour(t *testing.T) {
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/status"):
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"is_connected": true, "is_logged_in": true}}), nil
		case req.URL.Path == "/chats":
			return jsonHTTPResponse(200, []map[string]any{{"jid": testNadiaJID, "last_message_time": "2026-01-15T09:00:00Z"}}), nil
		}
		return jsonHTTPResponse(200, []map[string]any{{"id": "late", "chat_jid": testNadiaJID, "sender_jid": testNadiaJID,
			"content": "Hello", "timestamp": "2026-01-15T08:00:00Z"}}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	pass := func(cursors core.ConnectorCursors, now string) core.Collection {
		col, err := conn.Collect(context.Background(), core.CollectRequest{Cursors: cursors, Now: now})
		if err != nil {
			t.Fatal(err)
		}
		return col
	}
	cursor := lateCursor(`{"ts":"2026-01-15T09:00:00Z","plancher":"2026-01-14T00:00:00Z"}`)
	col := pass(cursor, "2026-01-15T10:00:00Z")
	if len(col.Messages) != 1 {
		t.Fatalf("never reread: %d messages", len(col.Messages))
	}
	stamped := lateCursor(`{"ts":"2026-01-15T09:00:00Z","plancher":"2026-01-14T00:00:00Z","relu_le":"2026-01-15T10:00:00Z"}`)
	if col := pass(stamped, "2026-01-15T10:30:00Z"); len(col.Messages) != 0 {
		t.Errorf("read half an hour ago: %d messages", len(col.Messages))
	}
	if col := pass(stamped, "2026-01-15T11:00:00Z"); len(col.Messages) != 1 {
		t.Errorf("read an hour ago: %d messages", len(col.Messages))
	}
}

func TestCollectKeepsTheWindowOfANewChatThatFailedToRead(t *testing.T) {
	failing := true
	conn, err := openWithTransport(t, baseSettings(), withLoggedIn(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/chats" {
			return jsonHTTPResponse(200, []map[string]any{{"jid": testNadiaJID}, {"jid": testGroupJID}}), nil
		}
		jid, id, at := testNadiaJID, "active", "2026-01-15T11:00:00Z"
		if strings.Contains(req.URL.Path, testGroupJID) {
			if failing {
				return textHTTPResponse(http.StatusOK, "<html>down</html>", nil), nil
			}
			jid, id, at = testGroupJID, "waiting", "2026-01-15T08:30:00Z"
		}
		return jsonHTTPResponse(200, []map[string]any{{"id": id, "chat_jid": jid, "sender_jid": testNadiaJID,
			"content": "Hello", "timestamp": at}}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	col := collectPass(t, conn, lateCursor(`{"ts":"2026-01-15T09:00:00Z"}`))
	if len(col.Warnings) != 1 || firstRef(col) != "wa:active" {
		t.Fatalf("failing pass: warnings = %v, first = %q", col.Warnings, firstRef(col))
	}
	failing = false
	next := collectPass(t, conn, col.Cursors)
	if len(next.Messages) != 1 || firstRef(next) != "wa:waiting" {
		t.Errorf("next pass: messages = %+v", next.Messages)
	}
}
