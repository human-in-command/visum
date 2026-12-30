package smsgateway

import (
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const (
	futureTestNow    = "2026-01-20T12:00:00Z"
	futureTestNormal = "2026-01-20T08:00:00Z"
	futureTestAhead  = "2026-01-30T12:00:00Z"
)

func TestCollectFutureSMSDoesNotAdvanceCursors(t *testing.T) {
	conn := lateInbox(t, map[string]string{"normal": futureTestNormal, "ahead": futureTestAhead})
	cursors := inboxCursorAt("2026-01-19T08:00:00Z")
	cursors["sms_depuis"] = []byte(`"2026-01-19T08:00:00Z"`)
	col, err := conn.Collect(t.Context(), core.CollectRequest{Now: futureTestNow, Cursors: cursors})
	if err != nil {
		t.Fatal(err)
	}
	if got := refs(col); !slices.Equal(got, []string{"sms:normal", "sms:ahead"}) {
		t.Errorf("messages = %v", got)
	}
	if got := string(col.Cursors["depuis"]); got != `"`+futureTestNormal+`"` {
		t.Errorf("depuis = %s", got)
	}
	if got := string(col.Cursors["sms_depuis"]); got != `"2026-01-19T08:00:00Z"` {
		t.Errorf("sms_depuis = %s", got)
	}
	chats, _ := parseChatStamps(col.Cursors)
	delete(chats, core.CursorFloorKey)
	if len(chats) != 1 || maxStamp(chats) != futureTestNormal {
		t.Errorf("chats = %v", chats)
	}
}

func TestCollectOnlyFutureSMSKeepsSince(t *testing.T) {
	const since = "2026-01-19T08:00:00Z"
	conn := lateInbox(t, map[string]string{"ahead": futureTestAhead})
	col, err := conn.Collect(t.Context(), core.CollectRequest{Now: futureTestNow, Cursors: inboxCursorAt(since)})
	if err != nil {
		t.Fatal(err)
	}
	if got := refs(col); !slices.Equal(got, []string{"sms:ahead"}) {
		t.Errorf("messages = %v", got)
	}
	if len(col.Channels) != 1 {
		t.Errorf("channels = %+v", col.Channels)
	}
	if got := string(col.Cursors["depuis"]); got != `"`+since+`"` {
		t.Errorf("depuis = %s", got)
	}
	chats, _ := parseChatStamps(col.Cursors)
	if got := maxStamp(chats); got != since {
		t.Errorf("chats = %v", chats)
	}
}
