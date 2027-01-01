package smsgateway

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
	message := func(id, at string) string {
		return `{"id":"` + id + `","type":"SMS","sender":"` + testNadiaTel + `","recipient":"` + testOwnerTel +
			`","contentPreview":"hello","createdAt":"` + at + `","attachments":[]}`
	}
	c, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		return textResponse(http.StatusOK, `[`+message("target", targetAt)+`,`+message("later1", laterAt)+`,`+
			message("later2", laterAt)+`,`+message("later3", laterAt)+`]`, nil), nil
	}), nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	readWindow(t, c, "sms:"+testNadiaTel)
}
