package gmessages

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func latePass(t *testing.T, cursors core.ConnectorCursors) core.Collection {
	t.Helper()
	bridge := newBridge(t)
	conn, err := openWithTransport(t, baseSettings(), bridge, nil)
	if err != nil {
		t.Fatal(err)
	}
	col, err := conn.Collect(context.Background(), core.CollectRequest{Cursors: cursors})
	if err != nil {
		t.Fatal(err)
	}
	return col
}

func TestCollectLateMessagesAndFloor(t *testing.T) {
	// the Nadia chat holds 09:00 and 09:05; its cursor stands at 09:02
	cursor := func(extra string) core.ConnectorCursors {
		return core.ConnectorCursors{"chats": json.RawMessage(
			`{"gm:` + testNadiaConv + `":{"ts":"2026-01-15T09:02:00Z"` + extra + `},"gm:` + testGroupConv +
				`":{"ts":"2026-01-15T08:10:00Z","dernier_id":"msg-g1"}}`)}
	}
	col := latePass(t, cursor(`,"plancher":"2026-01-15T08:00:00Z"`))
	if len(col.Messages) != 2 {
		t.Errorf("within the margin: %d messages", len(col.Messages))
	}
	col = latePass(t, cursor(""))
	if len(col.Messages) != 1 || col.Messages[0].ReceivedAt != "2026-01-15T09:05:00Z" {
		t.Errorf("right after the upgrade: %+v", col.Messages)
	}
	if floor := decodeCursors(t, col)["gm:"+testNadiaConv].Floor; floor != "2026-01-15T09:02:00Z" {
		t.Errorf("floor = %q", floor)
	}
}

func TestCollectLoadedMarginIsNoGap(t *testing.T) {
	// every page says there is more, but the pages reach what was already read
	bridge := newBridge(t)
	page := 0
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(req.URL.Path, "/messages") {
			return bridge.RoundTrip(req)
		}
		page++
		return jsonResponse(200, listBody(bridge.messages[testNadiaConv], true, strconv.Itoa(page))), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	col, err := conn.Collect(context.Background(), core.CollectRequest{Cursors: core.ConnectorCursors{
		"chats": json.RawMessage(`{"gm:` + testNadiaConv + `":{"ts":"2026-01-15T09:02:00Z"},"gm:` + testGroupConv +
			`":{"ts":"2026-01-15T08:10:00Z","dernier_id":"msg-g1"}}`)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(col.Gaps) != 0 || len(col.Warnings) != 0 {
		t.Errorf("gaps = %+v, warnings = %v", col.Gaps, col.Warnings)
	}
}

func TestCollectUnchangedChatIsRereadHourlyWhileActive(t *testing.T) {
	// the list says nothing moved in the group since 08:10: its last message is under 24 hours old, so it is read
	// again once an hour, and stamped with the time it was read
	cursors := core.ConnectorCursors{"chats": json.RawMessage(
		`{"gm:` + testGroupConv + `":{"ts":"2026-01-15T08:10:00Z","dernier_id":"msg-g1"}}`)}
	for now, want := range map[string]int{"2026-01-15T10:00:00Z": 1, "": 0} {
		bridge := newBridge(t)
		bridge.chats = bridge.chats[1:]
		conn, err := openWithTransport(t, baseSettings(), bridge, nil)
		if err != nil {
			t.Fatal(err)
		}
		col, err := conn.Collect(context.Background(), core.CollectRequest{Cursors: cursors, Now: now})
		if err != nil {
			t.Fatal(err)
		}
		if got := bridge.count("/chats/" + testGroupConv + "/messages"); got != want {
			t.Errorf("now %q: %d reads, want %d", now, got, want)
		}
		if at := decodeCursors(t, col)["gm:"+testGroupConv].RereadAt; at != now {
			t.Errorf("now %q: relu_le = %q", now, at)
		}
	}
	// read at 10:00: not again at 10:30, again at 11:00
	stamped := core.ConnectorCursors{"chats": json.RawMessage(
		`{"gm:` + testGroupConv + `":{"ts":"2026-01-15T08:10:00Z","dernier_id":"msg-g1","relu_le":"2026-01-15T10:00:00Z"}}`)}
	for now, want := range map[string]int{"2026-01-15T10:30:00Z": 0, "2026-01-15T11:00:00Z": 1} {
		bridge := newBridge(t)
		bridge.chats = bridge.chats[1:]
		conn, err := openWithTransport(t, baseSettings(), bridge, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Collect(context.Background(), core.CollectRequest{Cursors: stamped, Now: now}); err != nil {
			t.Fatal(err)
		}
		if got := bridge.count("/chats/" + testGroupConv + "/messages"); got != want {
			t.Errorf("now %q, read at 10:00: %d reads, want %d", now, got, want)
		}
	}
}
