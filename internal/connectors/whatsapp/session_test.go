package whatsapp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// statusPath is the session status of the synthetic device slot.
var statusPath = "/devices/" + wire.QuotePath(testDeviceID) + "/status"

// withLoggedIn answers the session status as logged in and hands every other request to next.
func withLoggedIn(next stubRoundTripper) stubRoundTripper {
	return func(req *http.Request) (*http.Response, error) {
		if req.URL.EscapedPath() == statusPath {
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"is_logged_in": true}}), nil
		}
		return next(req)
	}
}

func TestChatUnchanged(t *testing.T) {
	cursor := chatCursor{TS: "2026-01-15T09:05:00Z"}
	cases := []struct {
		name string
		raw  map[string]any
		prev chatCursor
		want bool
	}{
		{"last message at the cursor", map[string]any{"last_message_time": "2026-01-15T09:05:00Z"}, cursor, true},
		{"last message before the cursor", map[string]any{"last_message_time": "2026-01-15T08:00:00Z"}, cursor, true},
		{"same instant in another zone", map[string]any{"last_message_time": "2026-01-15T11:05:00+02:00"}, cursor, true},
		// Times are kept to the second (core.ToUTCISO), the cursor too: a fraction inside the cursor's second is that second.
		{"fraction inside the cursor's second", map[string]any{"last_message_time": "2026-01-15T09:05:00.5Z"}, cursor, true},
		{"next second", map[string]any{"last_message_time": "2026-01-15T09:05:01Z"}, cursor, false},
		{"last message after the cursor", map[string]any{"last_message_time": "2026-01-15T09:06:00Z"}, cursor, false},
		{"unknown last message time", map[string]any{}, cursor, false},
		{"unreadable last message time", map[string]any{"last_message_time": "yesterday"}, cursor, false},
		{"no cursor time", map[string]any{"last_message_time": "2026-01-15T08:00:00Z"}, chatCursor{}, false},
	}
	for _, tc := range cases {
		if got := chatUnchanged(tc.raw, tc.prev); got != tc.want {
			t.Errorf("%s: got %t, want %t", tc.name, got, tc.want)
		}
	}
}

func TestCollectRefusesALoggedOutDevice(t *testing.T) {
	noDevice := baseSettings()
	delete(noDevice, "WHATSAPP_DEVICE")
	cases := []struct {
		name     string
		settings map[string]string
		path     string
		answer   map[string]any
	}{
		{"configured slot logged out", baseSettings(), statusPath,
			map[string]any{"results": map[string]any{"is_connected": true, "is_logged_in": false}}},
		{"no slot logged in", noDevice, "/devices",
			map[string]any{"results": []any{map[string]any{"id": "slot-a", "state": "disconnected"}}}},
	}
	for _, tc := range cases {
		var calls []string
		conn, err := openWithTransport(t, tc.settings, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			calls = append(calls, req.URL.EscapedPath())
			if req.URL.EscapedPath() == tc.path {
				return jsonHTTPResponse(200, tc.answer), nil
			}
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": []any{}}}), nil
		}), nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.Collect(context.Background(), core.CollectRequest{})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired {
			t.Fatalf("%s: expected auth_required, got %v", tc.name, err)
		}
		if len(calls) != 1 || calls[0] != tc.path {
			t.Fatalf("%s: expected the status read only, got %v", tc.name, calls)
		}
	}
}

func TestStatusErrorDoesNotNameTheDeviceSlot(t *testing.T) {
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		return jsonHTTPResponse(http.StatusBadRequest, map[string]any{}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Collect(context.Background(), core.CollectRequest{})
	if err == nil || strings.Contains(err.Error(), testDeviceID) {
		t.Fatalf("expected an error that does not name the device slot, got %v", err)
	}
}

func TestCollectSkipsUnchangedChats(t *testing.T) {
	read := map[string]int{}
	chats := []map[string]any{
		{"jid": testNadiaJID, "last_message_time": "2026-01-15T09:00:00Z"},
		{"jid": testGroupJID, "last_message_time": "2026-01-15T08:30:00Z"},
	}
	conn, err := openWithTransport(t, baseSettings(), withLoggedIn(func(req *http.Request) (*http.Response, error) {
		path := req.URL.EscapedPath()
		switch path {
		case "/chats":
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": chats}}), nil
		case "/chat/" + wire.QuotePath(testGroupJID) + "/messages":
			read[testGroupJID]++
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": []map[string]any{
				{"id": "G2", "chat_jid": testGroupJID, "sender_jid": testClaireJID, "content": "New", "timestamp": "2026-01-15T08:30:00Z"},
			}}}), nil
		case "/chat/" + wire.QuotePath(testNadiaJID) + "/messages":
			read[testNadiaJID]++
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": []any{}}}), nil
		}
		return jsonHTTPResponse(404, map[string]any{}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	cursors := core.ConnectorCursors{"chats": []byte(`{"wa:` + testNadiaJID + `":{"ts":"2026-01-15T09:00:00Z","vus":["wa:W1"]},` +
		`"wa:` + testGroupJID + `":{"ts":"2026-01-15T08:00:00Z","vus":["wa:G1"]}}`)}
	col, err := conn.Collect(context.Background(), core.CollectRequest{Cursors: cursors})
	if err != nil {
		t.Fatal(err)
	}
	if read[testNadiaJID] != 0 || read[testGroupJID] != 1 {
		t.Fatalf("expected only the changed chat read, got %v", read)
	}
	if len(col.Messages) != 1 || col.Messages[0].Ref != "wa:G2" {
		t.Fatalf("expected wa:G2 only, got %+v", col.Messages)
	}
	if !strings.Contains(string(col.Cursors["chats"]), `"wa:`+testNadiaJID+`":{"ts":"2026-01-15T09:00:00Z"`) {
		t.Fatalf("the skipped chat lost its cursor: %s", col.Cursors["chats"])
	}
}
