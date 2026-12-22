package whatsapp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var gapStart = time.Date(2026, 1, 15, 8, 0, 0, 0, time.UTC)

// pagedChat is one chat of total messages, one a minute from gapStart, served as the bridge does: paged by offset,
// from start_time included, newest first unless oldestFirst.
func pagedChat(t *testing.T, total int, oldestFirst bool) *Connector {
	t.Helper()
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/status"):
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"is_connected": true, "is_logged_in": true}}), nil
		case req.URL.Path == "/chats":
			return jsonHTTPResponse(200, []map[string]any{{"jid": testNadiaJID, "name": "Nadia Essai"}}), nil
		}
		query := req.URL.Query()
		after, _ := time.Parse(time.RFC3339, query.Get("start_time"))
		var items []map[string]any
		for i := range total {
			if at := gapStart.Add(time.Duration(i) * time.Minute); !at.Before(after) {
				items = append(items, map[string]any{"id": fmt.Sprintf("M%d", i), "chat_jid": testNadiaJID,
					"sender_jid": testNadiaJID, "content": "Hello", "timestamp": at.Format(time.RFC3339)})
			}
		}
		if !oldestFirst {
			slices.Reverse(items)
		}
		offset, _ := strconv.Atoi(query.Get("offset"))
		offset = min(offset, len(items))
		return jsonHTTPResponse(200, items[offset:min(offset+defaultPageSize, len(items))]), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func gapMinute(i int) string {
	return gapStart.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
}

func chatCursorAt(ts string) core.ConnectorCursors {
	return core.ConnectorCursors{"chats": json.RawMessage(`{"wa:33639980002@s.whatsapp.net":{"ts":"` + ts + `"}}`)}
}

func collectPass(t *testing.T, conn *Connector, cursors core.ConnectorCursors) core.Collection {
	t.Helper()
	col, err := conn.Collect(context.Background(), core.CollectRequest{Cursors: cursors})
	if err != nil {
		t.Fatal(err)
	}
	return col
}

func TestCollectChatCutRecordsAGap(t *testing.T) {
	col := collectPass(t, pagedChat(t, 350, false), chatCursorAt(gapMinute(0)))
	want := core.CollectionGap{Channel: "wa:" + testNadiaJID, From: gapMinute(0), To: gapMinute(50), Reason: core.GapPageLimit}
	if !slices.Equal(col.Gaps, []core.CollectionGap{want}) || len(col.Warnings) != 1 ||
		!strings.HasPrefix(col.Warnings[0], "whatsapp "+testNadiaJID+" : ") {
		t.Errorf("gaps = %+v, warnings = %v", col.Gaps, col.Warnings)
	}
}

func TestCollectChatCutOldestFirstReadsOn(t *testing.T) {
	conn := pagedChat(t, 350, true)
	first := collectPass(t, conn, chatCursorAt(gapMinute(0)))
	if len(first.Gaps) != 0 || len(first.Warnings) != 1 || len(first.Messages) != 300 {
		t.Fatalf("first pass: gaps = %+v, warnings = %v, messages = %d", first.Gaps, first.Warnings, len(first.Messages))
	}
	next := collectPass(t, conn, first.Cursors)
	if len(next.Gaps) != 0 || len(next.Warnings) != 0 || len(next.Messages) != 50 {
		t.Errorf("next pass: gaps = %+v, warnings = %v, messages = %d", next.Gaps, next.Warnings, len(next.Messages))
	}
}

func TestCollectChatGapBounds(t *testing.T) {
	// a chat discovered after the first pass, all of it newer than what is known: the start is unknown
	other := core.ConnectorCursors{"chats": json.RawMessage(`{"wa:33639980003@s.whatsapp.net":{"ts":"` + gapMinute(0) + `"}}`)}
	col := collectPass(t, pagedChat(t, 350, false), other)
	if len(col.Gaps) != 1 || col.Gaps[0].From != "" || col.Gaps[0].To != gapMinute(50) {
		t.Errorf("unknown start: gaps = %+v", col.Gaps)
	}
	later := core.ConnectorCursors{"chats": json.RawMessage(`{"wa:33639980003@s.whatsapp.net":{"ts":"` + gapMinute(400) + `"}}`)}
	for name, c := range map[string]struct {
		total   int
		cursors core.ConnectorCursors
	}{
		"under the cap":            {250, chatCursorAt(gapMinute(0))},
		"first pass":               {350, core.ConnectorCursors{}},
		"old chat, nothing missed": {350, later},
	} {
		if col := collectPass(t, pagedChat(t, c.total, false), c.cursors); len(col.Gaps) != 0 || len(col.Warnings) != 0 {
			t.Errorf("%s: gaps = %+v, warnings = %v", name, col.Gaps, col.Warnings)
		}
	}
}
