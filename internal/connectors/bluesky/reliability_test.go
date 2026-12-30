package bluesky

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const testSessionJSON = `{"accessJwt":"` + testAccessJWT + `","refreshJwt":"` + testRefreshJWT +
	`","handle":"` + testHandle + `","did":"` + testOwnerDID + `"}`

func openRouted(t *testing.T, route func(path string) (int, string)) *Connector {
	t.Helper()
	c, err := openTestConnector(t, map[string]string{
		settingHandle:      testHandle,
		settingAppPassword: testAppPassword,
		settingPDSURL:      testBaseURL,
	}, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		path := req.URL.Path + "?" + req.URL.RawQuery
		if path == "/xrpc/"+createSessionNSID+"?" {
			return jsonResponse(http.StatusOK, testSessionJSON), nil
		}
		status, body := route(path)
		return jsonResponse(status, body), nil
	}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return c
}

func syntheticMessage(id, sentAt string) string {
	return `{"$type":"` + messageViewType + `","id":"` + id + `","rev":"rev_9","text":"` + id +
		`","sentAt":"` + sentAt + `","sender":{"did":"` + testPeerDID + `"}}`
}

func syntheticLog(rev, message string) string {
	return `{"$type":"` + logCreateMessageType + `","rev":"` + rev + `","convoId":"c1","message":` + message + `}`
}

func syntheticConvo() string {
	return `{"id":"c1","members":[{"did":"` + testOwnerDID + `","handle":"` + testHandle + `"},{"did":"` +
		testPeerDID + `","handle":"alex.example.test","displayName":"Alex"}]}`
}

func TestFirstPassTakesLogCursorBeforeScan(t *testing.T) {
	ctx := context.Background()
	scanned := syntheticMessage("m1", "2026-01-15T08:00:00Z")
	concurrent := syntheticMessage("m2", "2026-01-15T08:00:30Z")
	var calls []string
	c := openRouted(t, func(path string) (int, string) {
		calls = append(calls, path)
		switch path {
		case "/xrpc/" + getLogNSID + "?":
			return http.StatusOK, `{"cursor":"rev_5","logs":[]}`
		case "/xrpc/" + listConvosNSID + "?limit=50":
			return http.StatusOK, `{"convos":[` + syntheticConvo() + `]}`
		case "/xrpc/" + getMessagesNSID + "?convoId=c1&limit=50":
			return http.StatusOK, `{"messages":[` + scanned + `]}`
		case "/xrpc/" + getLogNSID + "?cursor=rev_5":
			return http.StatusOK, `{"cursor":"rev_7","logs":[` +
				syntheticLog("rev_6", scanned) + `,` + syntheticLog("rev_7", concurrent) + `]}`
		default:
			return http.StatusOK, `{"cursor":"rev_7","logs":[]}`
		}
	})

	first, err := c.Collect(ctx, core.CollectRequest{Now: "2026-01-15T08:01:00Z"})
	if err != nil {
		t.Fatalf("first collect: %v", err)
	}
	if len(calls) < 2 || calls[0] != "/xrpc/"+getLogNSID+"?" || calls[1] != "/xrpc/"+listConvosNSID+"?limit=50" {
		t.Fatalf("getLog must come before listConvos: %v", calls)
	}
	var cursor chatCursor
	if err := json.Unmarshal(first.Cursors["chats"], &cursor); err != nil || cursor.LogCursor != "rev_5" {
		t.Fatalf("expected the cursor taken before the scan: %+v err=%v", cursor, err)
	}
	second, err := c.Collect(ctx, core.CollectRequest{Now: "2026-01-15T08:02:00Z", Cursors: first.Cursors})
	if err != nil || len(second.Messages) != 1 || second.Messages[0].Ref != "bsky:c1:m2" {
		t.Fatalf("expected only the concurrent message: %+v err=%v", second.Messages, err)
	}
}

func TestLogEntryResolvesAuthorThroughConvo(t *testing.T) {
	c := openRouted(t, func(path string) (int, string) {
		if path == "/xrpc/"+getConvoNSID+"?convoId=c1" {
			return http.StatusOK, `{"convo":` + syntheticConvo() + `}`
		}
		return http.StatusOK, `{"cursor":"rev_2","logs":[` +
			syntheticLog("rev_2", syntheticMessage("m1", "2026-01-15T08:00:00Z")) + `]}`
	})
	col, err := c.Collect(context.Background(), core.CollectRequest{
		Now:     "2026-01-15T08:01:00Z",
		Cursors: core.ConnectorCursors{"chats": json.RawMessage(`{"log_cursor":"rev_1"}`)},
	})
	if err != nil || len(col.Messages) != 1 || col.Messages[0].Author.Name != "Alex" {
		t.Fatalf("expected the author name from the convo members: %+v err=%v", col.Messages, err)
	}
}

func TestRefreshSessionKeepsSessionOnTransientError(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		code   string
		kept   bool
	}{
		{"unavailable", http.StatusServiceUnavailable, `{}`, core.CodeExternal, true},
		{"rate limited", http.StatusTooManyRequests, `{}`, core.CodeRateLimited, true},
		{"unauthorized", http.StatusUnauthorized, `{}`, core.CodeAuthRequired, false},
		{"expired", http.StatusBadRequest, `{"error":"ExpiredToken"}`, core.CodeAuthRequired, false},
		{"invalid", http.StatusBadRequest, `{"error":"InvalidToken"}`, core.CodeAuthRequired, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := openRouted(t, func(string) (int, string) { return tc.status, tc.body })
			sess, err := c.ensureSession(ctx)
			if err != nil {
				t.Fatalf("session: %v", err)
			}
			_, err = c.refreshSession(ctx, sess.accessJwt)
			var ce *core.ConnectorError
			if !errors.As(err, &ce) || ce.Code != tc.code {
				t.Fatalf("expected %s, got %v", tc.code, err)
			}
			if kept := c.session != nil; kept != tc.kept {
				t.Fatalf("session kept=%v, want %v", kept, tc.kept)
			}
		})
	}
}

func TestSameSecondMessagesAreChronological(t *testing.T) {
	ctx := context.Background()
	c := openRouted(t, func(path string) (int, string) {
		if path == "/xrpc/"+getConvoNSID+"?convoId=c1" {
			return http.StatusOK, `{"convo":` + syntheticConvo() + `}`
		}
		return http.StatusOK, `{"messages":[` +
			syntheticMessage("m_a", "2026-01-15T08:00:00.900Z") + `,` +
			syntheticMessage("m_b", "2026-01-15T08:00:00.100Z") + `]}`
	})
	want := []string{"bsky:c1:m_b", "bsky:c1:m_a"}
	refs := func(messages []core.SourceMessage) []string {
		out := make([]string, 0, len(messages))
		for _, message := range messages {
			out = append(out, message.Ref)
		}
		return out
	}

	read, err := c.ReadChat(ctx, core.ChatQuery{Ref: "bsky:c1"})
	if err != nil || !slices.Equal(refs(read), want) {
		t.Fatalf("ReadChat order: %v err=%v", refs(read), err)
	}
	page, err := c.PageHistoryChat(ctx, "bsky:c1", "", "")
	if err != nil || !slices.Equal(refs(page.Messages), want) {
		t.Fatalf("PageHistoryChat order: %v err=%v", refs(page.Messages), err)
	}
}
