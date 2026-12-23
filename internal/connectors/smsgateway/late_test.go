package smsgateway

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// lateInbox is an inbox whose content the test changes between passes, answered newest first from `from` included.
func lateInbox(t *testing.T, at map[string]string) core.ConnectorRead {
	t.Helper()
	conn, err := openWithTransport(t, baseSettings(), withHealthy(func(req *http.Request) (*http.Response, error) {
		after, _ := time.Parse(time.RFC3339, req.URL.Query().Get("from"))
		items := []map[string]any{}
		for id, stamp := range at {
			if when, _ := time.Parse(time.RFC3339, stamp); !when.Before(after) {
				items = append(items, map[string]any{"id": id, "sender": testNadiaTel, "createdAt": stamp})
			}
		}
		slices.SortFunc(items, func(a, b map[string]any) int {
			return -compareStamps(fmt.Sprint(a["createdAt"]), fmt.Sprint(b["createdAt"]))
		})
		return jsonResponse(200, items), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func compareStamps(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func refs(col core.Collection) []string {
	out := []string{}
	for _, m := range col.Messages {
		out = append(out, m.Ref)
	}
	return out
}

func TestCollectLateSMSIsAskedAgain(t *testing.T) {
	inbox := map[string]string{"first": "2026-01-10T08:00:00Z"}
	conn := lateInbox(t, inbox)
	cursors := collectPass(t, conn, core.ConnectorCursors{}).Cursors
	inbox["next"] = "2026-01-20T08:00:00Z"
	cursors = collectPass(t, conn, cursors).Cursors

	inbox["late"] = "2026-01-19T08:00:00Z"
	inbox["tooLate"] = "2026-01-15T08:00:00Z"
	col := collectPass(t, conn, cursors)
	want := []string{"sms:late", "sms:next"}
	if got := refs(col); !slices.Equal(got, want) {
		t.Errorf("messages = %v, want %v", got, want)
	}
	if string(col.Cursors["depuis"]) != `"2026-01-20T08:00:00Z"` {
		t.Errorf("the cursor keeps its meaning: depuis = %s", col.Cursors["depuis"])
	}
}

func TestCollectMarginNeverBringsBackThePast(t *testing.T) {
	inbox := map[string]string{"old": "2026-01-19T07:00:00Z", "recent": "2026-01-20T08:00:00Z"}
	conn := lateInbox(t, inbox)
	first, err := conn.Collect(t.Context(), core.CollectRequest{MailLimit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := refs(collectPass(t, conn, first.Cursors)); !slices.Equal(got, []string{"sms:recent"}) {
		t.Errorf("right after the first pass: %v", got)
	}
	// a base written before the margin: its cursor has no floor
	upgraded := collectPass(t, conn, inboxCursorAt("2026-01-20T08:00:00Z"))
	if got := refs(upgraded); !slices.Equal(got, []string{"sms:recent"}) {
		t.Errorf("right after the upgrade: %v", got)
	}
	inbox["newer"] = "2026-01-21T08:00:00Z"
	later := collectPass(t, conn, upgraded.Cursors)
	if got := refs(collectPass(t, conn, later.Cursors)); !slices.Equal(got, []string{"sms:recent", "sms:newer"}) {
		t.Errorf("the floor stays: %v", got)
	}
}

func TestCollectLoadedMarginIsNoGap(t *testing.T) {
	// the pages are all full, but they reach what was already read
	conn := pagedInbox(t, 1050, false)
	cursors := inboxCursorAt(gapMinute(100))
	cursors["chats"] = []byte(`{"@plancher":"` + gapMinute(0) + `"}`)
	col := collectPass(t, conn, cursors)
	if len(col.Gaps) != 0 || len(col.Warnings) != 0 {
		t.Errorf("gaps = %+v, warnings = %v", col.Gaps, col.Warnings)
	}
}
