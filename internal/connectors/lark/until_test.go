package lark

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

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
	var chatQuery url.Values
	fake := &fakeLark{containers: map[string]func() *http.Response{"oc_1": func() *http.Response {
		return pageOf(textItem("later3", "", laterAt), textItem("later2", "", laterAt),
			textItem("later1", "", laterAt), textItem("target", "", targetAt))
	}}}
	token := storedToken(time.Hour)
	c, _ := openTestConnector(t, baseSettings(), &token, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == messagesPath {
			chatQuery = req.URL.Query()
		}
		return fake.RoundTrip(req)
	}))
	readWindow(t, c, "lk:oc_1")
	if got := chatQuery.Get("end_time"); got != "1768464001" {
		t.Fatalf("end_time = %q", got)
	}
}
