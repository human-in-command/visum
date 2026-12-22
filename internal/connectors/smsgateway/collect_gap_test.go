package smsgateway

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

var gapStart = time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)

// pagedInbox is an inbox of total messages, one a minute from gapStart, served as the gateway does: paged by offset,
// from `from` included, newest first unless oldestFirst.
func pagedInbox(t *testing.T, total int, oldestFirst bool) core.ConnectorRead {
	t.Helper()
	conn, err := openWithTransport(t, baseSettings(), withHealthy(func(req *http.Request) (*http.Response, error) {
		query := req.URL.Query()
		after, _ := time.Parse(time.RFC3339, query.Get("from"))
		items := []map[string]any{}
		for i := range total {
			if at := gapStart.Add(time.Duration(i) * time.Minute); !at.Before(after) {
				items = append(items, map[string]any{"id": fmt.Sprintf("s%d", i), "sender": testNadiaTel,
					"createdAt": at.Format(time.RFC3339)})
			}
		}
		if !oldestFirst {
			slices.Reverse(items)
		}
		offset, _ := strconv.Atoi(query.Get("offset"))
		limit, _ := strconv.Atoi(query.Get("limit"))
		offset = min(offset, len(items))
		return jsonResponse(200, items[offset:min(offset+limit, len(items))]), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func gapMinute(i int) string {
	return gapStart.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
}

func inboxCursorAt(ts string) core.ConnectorCursors {
	return core.ConnectorCursors{"chats": json.RawMessage(`{}`), "depuis": json.RawMessage(`"` + ts + `"`)}
}

func collectPass(t *testing.T, conn core.ConnectorRead, cursors core.ConnectorCursors) core.Collection {
	t.Helper()
	col, err := conn.Collect(context.Background(), core.CollectRequest{Cursors: cursors})
	if err != nil {
		t.Fatal(err)
	}
	return col
}

func TestCollectInboxCutRecordsAGap(t *testing.T) {
	col := collectPass(t, pagedInbox(t, 1050, false), inboxCursorAt(gapMinute(0)))
	want := core.CollectionGap{Channel: "inbox", From: gapMinute(0), To: gapMinute(50), Reason: core.GapPageLimit}
	if !slices.Equal(col.Gaps, []core.CollectionGap{want}) || len(col.Warnings) != 1 ||
		!strings.HasPrefix(col.Warnings[0], "sms_gateway inbox : ") {
		t.Errorf("gaps = %+v, warnings = %v", col.Gaps, col.Warnings)
	}
	unknown := collectPass(t, pagedInbox(t, 1050, false), core.ConnectorCursors{"chats": json.RawMessage(`{}`)})
	if len(unknown.Gaps) != 1 || unknown.Gaps[0].From != "" || unknown.Gaps[0].To != gapMinute(50) {
		t.Errorf("unknown start: gaps = %+v", unknown.Gaps)
	}
}

func TestCollectInboxCutOldestFirstReadsOn(t *testing.T) {
	conn := pagedInbox(t, 1050, true)
	first := collectPass(t, conn, inboxCursorAt(gapMinute(0)))
	if len(first.Gaps) != 0 || len(first.Warnings) != 1 || len(first.Messages) != 1000 {
		t.Fatalf("first pass: gaps = %+v, warnings = %v, messages = %d", first.Gaps, first.Warnings, len(first.Messages))
	}
	next := collectPass(t, conn, first.Cursors)
	// the message of the cursor is read again: `from` is inclusive, the store knows it
	if len(next.Gaps) != 0 || len(next.Warnings) != 0 || len(next.Messages) != 51 {
		t.Errorf("next pass: gaps = %+v, warnings = %v, messages = %d", next.Gaps, next.Warnings, len(next.Messages))
	}
}

func TestCollectInboxUnderTheCap(t *testing.T) {
	col := collectPass(t, pagedInbox(t, 950, false), inboxCursorAt(gapMinute(0)))
	if len(col.Gaps) != 0 || len(col.Warnings) != 0 {
		t.Errorf("gaps = %+v, warnings = %v", col.Gaps, col.Warnings)
	}
}
