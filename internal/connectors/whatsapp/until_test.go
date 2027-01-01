package whatsapp

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const (
	beforeTarget = "2026-01-15T07:59:59Z"
	targetAt     = "2026-01-15T08:00:00Z"
	afterTarget  = "2026-01-15T08:00:01Z"
	laterAt      = "2026-01-15T09:00:00Z"
)

func readWindow(t *testing.T, c *Connector, ref string) {
	t.Helper()
	got, err := c.ReadChat(context.Background(), core.ChatQuery{Ref: ref, After: beforeTarget, Until: afterTarget, Limit: 2})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got) != 1 || !strings.HasSuffix(got[0].Ref, "target") {
		t.Fatalf("messages = %+v", got)
	}
}

func TestReadChatStopsAtUntil(t *testing.T) {
	var end string
	message := func(id, at string) map[string]any {
		return map[string]any{"id": id, "chat_jid": testNadiaJID, "sender_jid": testNadiaJID,
			"content": "hello", "timestamp": at, "is_from_me": false}
	}
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		end = req.URL.Query().Get("end_time")
		return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": []any{
			message("later3", laterAt), message("later2", laterAt), message("later1", laterAt), message("target", targetAt),
		}, "pagination": map[string]any{"total": 4}}}), nil
	}), nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	readWindow(t, conn, "wa:"+testNadiaJID)
	if end != afterTarget {
		t.Fatalf("end_time = %q", end)
	}
}
