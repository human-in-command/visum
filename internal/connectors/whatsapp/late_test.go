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
	// one message a minute from gapStart; the cursor stands at minute 10, and nothing was read before minute 5
	col := collectPass(t, pagedChat(t, 12, false), lateCursor(`{"ts":"`+gapMinute(10)+`","plancher":"`+gapMinute(5)+`"}`))
	if len(col.Messages) != 7 || col.Messages[0].ReceivedAt != gapMinute(5) {
		t.Errorf("messages = %d, first = %q", len(col.Messages), firstRef(col))
	}
}

func TestCollectMarginNeverBringsBackThePast(t *testing.T) {
	// a base written before the margin: its cursor has no floor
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
	// already seen and more than the seen cap: nothing comes twice
	next := collectPass(t, pagedChat(t, 350, false), col.Cursors)
	if len(next.Messages) != 0 {
		t.Errorf("next pass: %d messages", len(next.Messages))
	}
}

func TestCollectUnchangedActiveChatIsRereadOnceAnHour(t *testing.T) {
	// the list says nothing moved since 09:00; a message stamped 08:00 was delivered since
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
