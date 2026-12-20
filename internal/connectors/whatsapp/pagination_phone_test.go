package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func TestWhatsAppUnreadablePagination(t *testing.T) {
	ctx := context.Background()

	// 1. Unreadable /chats response (HTML or truncated JSON) fails Collect with *core.ConnectorError and sends Accept.
	for _, body := range []string{"<html><body>login</body></html>", `{"results":{"data":[`} {
		var acceptSeen string
		conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			acceptSeen = req.Header.Get("Accept")
			return textHTTPResponse(http.StatusOK, body, nil), nil
		}), nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.Collect(ctx, core.CollectRequest{})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeExternal || core.WriteMayHaveLeft(err) {
			t.Fatalf("expected CodeExternal ConnectorError for body %q, got %v", body, err)
		}
		if acceptSeen != "application/json" {
			t.Fatalf("expected Accept: application/json, got %q", acceptSeen)
		}
	}

	// 2. Error or unreadable JSON on page 2 of /chats is never swallowed.
	fullPage := make([]map[string]any, defaultPageSize)
	for i := range fullPage {
		fullPage[i] = map[string]any{"jid": "status@broadcast"}
	}
	page2Conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("offset") == "0" {
			return jsonHTTPResponse(200, map[string]any{
				"results": map[string]any{
					"data":       fullPage,
					"pagination": map[string]any{"limit": defaultPageSize, "offset": 0, "total": defaultPageSize + 1},
				},
			}), nil
		}
		return textHTTPResponse(http.StatusOK, "<html>page2-broken</html>", nil), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := page2Conn.Collect(ctx, core.CollectRequest{}); err == nil {
		t.Fatal("expected page 2 unreadable error on /chats")
	}

	// 3. Unreadable /messages for one chat warns, freezes that chat's cursor, and still collects other chats.
	chatsData := []map[string]any{
		{"jid": testNadiaJID, "name": "Nadia Essai"},
		{"jid": testGroupJID, "name": "Family"},
	}
	seeded := core.ConnectorCursors{
		"v": json.RawMessage("1"),
		"chats": json.RawMessage(`{
			"wa:` + testNadiaJID + `":{"ts":"2026-01-15T09:00:00Z","vus":["wa:W1"]},
			"wa:` + testGroupJID + `":{"ts":"2026-01-15T08:00:00Z","vus":["wa:G1"]}
		}`),
	}
	chatFailConn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.EscapedPath() {
		case "/chats":
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": chatsData}}), nil
		case "/chat/" + wire.QuotePath(testGroupJID) + "/messages":
			return textHTTPResponse(http.StatusOK, "<html>bad-chat</html>", nil), nil
		case "/chat/" + wire.QuotePath(testNadiaJID) + "/messages":
			return jsonHTTPResponse(200, map[string]any{
				"results": map[string]any{
					"data": []map[string]any{
						{"id": "W2", "chat_jid": testNadiaJID, "sender_jid": testNadiaJID, "content": "Hi", "timestamp": "2026-01-15T09:05:00Z"},
					},
				},
			}), nil
		default:
			return jsonHTTPResponse(404, map[string]any{}), nil
		}
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	col, err := chatFailConn.Collect(ctx, core.CollectRequest{Cursors: seeded})
	if err != nil {
		t.Fatalf("expected partial collection on one unreadable chat, got err=%v", err)
	}
	if len(col.Messages) != 1 || col.Messages[0].Ref != "wa:W2" {
		t.Fatalf("expected Nadia's wa:W2, got %+v", col.Messages)
	}
	if len(col.Warnings) != 1 || !strings.Contains(col.Warnings[0], testGroupJID) {
		t.Fatalf("expected warning naming failed group, got %v", col.Warnings)
	}
	var updated map[string]chatCursor
	if err := json.Unmarshal(col.Cursors["chats"], &updated); err != nil {
		t.Fatalf("unmarshal cursors: %v", err)
	}
	if updated["wa:"+testGroupJID].TS != "2026-01-15T08:00:00Z" || updated["wa:"+testNadiaJID].TS != "2026-01-15T09:05:00Z" {
		t.Fatalf("unexpected cursors after unreadable chat: %+v", updated)
	}
}

func TestWhatsAppDefaultCountryCode(t *testing.T) {
	ctx := context.Background()
	var requestedPaths []string
	var sentPhones []string

	rt := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		requestedPaths = append(requestedPaths, req.URL.EscapedPath())
		if req.Method == http.MethodPost && req.URL.EscapedPath() == "/send/message" {
			var body struct {
				Phone string `json:"phone"`
			}
			_ = json.NewDecoder(req.Body).Decode(&body)
			sentPhones = append(sentPhones, body.Phone)
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"message_id": "OK-1"}}), nil
		}
		return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": []any{}}}), nil
	})

	conn, err := openWithTransport(t, baseSettings(), rt, mapConfig{"general.default_country_code": "33"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := conn.ReadChat(ctx, core.ChatQuery{Ref: "06 39 98 00 02"}); err != nil {
		t.Fatalf("ReadChat national number failed: %v", err)
	}
	if members, err := conn.ChatMembers(ctx, "0639980002"); err != nil || len(members) != 2 || members[1].MessagingID != "wa:"+testNadiaJID {
		t.Fatalf("ChatMembers national number failed: members=%+v err=%v", members, err)
	}

	authSend, _ := contracttest.Authorize(core.PreflightActionMessage, "0639980002")
	if _, err := conn.SendChat(ctx, authSend, core.ChatMessageWrite{ChatRef: "0639980002", Body: "Hello"}); err != nil {
		t.Fatalf("SendChat national number failed: %v", err)
	}

	authOpen, _ := contracttest.Authorize(core.PreflightActionMessage, "chat-nouveau:9")
	if _, err := conn.OpenChat(ctx, authOpen, core.NewChatWrite{
		TargetRef:  "chat-nouveau:9",
		Recipients: []core.ChatTarget{{User: "0639980002", By: "telephone", Name: "Nadia Essai"}},
		Body:       "First",
	}); err != nil {
		t.Fatalf("OpenChat national number failed: %v", err)
	}

	// Full JID keeps its own country code regardless of default_country_code.
	if _, err := conn.ReadChat(ctx, core.ChatQuery{Ref: "wa:447700900123@s.whatsapp.net"}); err != nil {
		t.Fatalf("ReadChat international JID failed: %v", err)
	}

	if !slices.Contains(requestedPaths, "/chat/"+wire.QuotePath(testNadiaJID)+"/messages") ||
		!slices.Contains(requestedPaths, "/chat/"+wire.QuotePath("447700900123@s.whatsapp.net")+"/messages") {
		t.Fatalf("unexpected requested paths: %v", requestedPaths)
	}
	if !slices.Equal(sentPhones, []string{testNadiaJID, testNadiaJID}) {
		t.Fatalf("unexpected sent phones: %v", sentPhones)
	}

	// Without default_country_code, national numbers are refused with 0 HTTP calls.
	noCodeCalls := 0
	noCodeConn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		noCodeCalls++
		return jsonHTTPResponse(200, map[string]any{}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := noCodeConn.ReadChat(ctx, core.ChatQuery{Ref: "0639980002"}); err == nil || noCodeCalls != 0 {
		t.Fatalf("expected refusal without default_country_code: err=%v calls=%d", err, noCodeCalls)
	}
}
