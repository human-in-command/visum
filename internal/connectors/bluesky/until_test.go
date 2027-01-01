package bluesky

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
	c := openRouted(t, func(path string) (int, string) {
		if strings.HasPrefix(path, "/xrpc/"+getConvoNSID+"?") {
			return http.StatusOK, `{"convo":` + syntheticConvo() + `}`
		}
		return http.StatusOK, `{"messages":[` + syntheticMessage("later2", laterAt) + `,` +
			syntheticMessage("later1", laterAt) + `,` + syntheticMessage("target", targetAt) + `]}`
	})
	readWindow(t, c, "bsky:c1")
}
