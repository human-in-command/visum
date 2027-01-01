package mattermost

import (
	"context"
	"io"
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
	posts := map[string]mmPost{}
	var order []string
	for _, item := range [][2]string{{"later3", laterAt}, {"later2", laterAt}, {"later1", laterAt}, {"target", targetAt}} {
		at, err := core.ParseUTC(item[1])
		if err != nil {
			t.Fatalf("instant: %v", err)
		}
		posts[item[0]] = syntheticPost(item[0], "u_alex", at.UnixMilli())
		order = append(order, item[0])
	}
	list := marshalPosts(t, mmPostList{Order: order, Posts: posts})
	c, err := openTestConnector(t, map[string]string{settingURL: testBaseURL, settingToken: testToken},
		stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			body := `[]`
			switch {
			case strings.HasSuffix(req.URL.Path, "/users/me"):
				body = `{"id":"u_owner","username":"camille"}`
			case strings.HasSuffix(req.URL.Path, "/posts"):
				body = list
			case strings.HasSuffix(req.URL.Path, "/channels/ch_1"):
				body = `{"id":"ch_1","type":"O"}`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	readWindow(t, c, "mm:ch_1")
}
