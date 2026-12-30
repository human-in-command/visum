package mattermost

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

type stubRoundTripper func(*http.Request) (*http.Response, error)

func (f stubRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestWriteGuardsAndPlannedCalls(t *testing.T) {
	ctx := context.Background()
	authChat, err := contracttest.Authorize(core.PreflightActionMessage, "mm:ch_1")
	if err != nil {
		t.Fatalf("authorize chat: %v", err)
	}
	authMail, err := contracttest.Authorize(core.PreflightActionMail, core.WriteOwnerMailRef)
	if err != nil {
		t.Fatalf("authorize mail: %v", err)
	}

	t.Run("send disabled when ENVOI absent or draft", func(t *testing.T) {
		for _, mode := range []string{"", "brouillon"} {
			calls := 0
			c, err := openTestConnector(t, map[string]string{
				settingURL:      testBaseURL,
				settingToken:    testToken,
				settingSendMode: mode,
			}, stubRoundTripper(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			}))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			_, err = c.SendChat(ctx, authChat, core.ChatMessageWrite{
				ChatRef: "mm:ch_1",
				Body:    "Hello",
			})
			if err == nil || calls != 0 {
				t.Fatalf("mode %q: expected refusal with 0 calls, got err=%v calls=%d", mode, err, calls)
			}
		}
	})

	t.Run("html images oversize and invalid target refused", func(t *testing.T) {
		calls := 0
		c, err := openTestConnector(t, map[string]string{
			settingURL:      testBaseURL,
			settingToken:    testToken,
			settingSendMode: directSendValue,
		}, stubRoundTripper(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		}))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if _, err := c.SendChat(ctx, authChat, core.ChatMessageWrite{ChatRef: "mm:ch_1", Body: "hi", HTML: true}); err == nil {
			t.Fatal("expected HTML refusal")
		}
		if _, err := c.SendChat(ctx, authChat, core.ChatMessageWrite{
			ChatRef: "mm:ch_1",
			Body:    "hi",
			Images:  []core.OutgoingFile{{Name: "a.png", Content: []byte("x")}},
		}); err == nil {
			t.Fatal("expected images refusal")
		}
		if _, err := c.SendChat(ctx, authChat, core.ChatMessageWrite{
			ChatRef: "mm:ch_1",
			Body:    strings.Repeat("x", MaxTextRunes+1),
		}); err == nil {
			t.Fatal("expected oversize body refusal")
		}
		badAuth, err := contracttest.Authorize(core.PreflightActionMessage, "invalid")
		if err != nil {
			t.Fatalf("authorize bad target: %v", err)
		}
		if _, err := c.SendChat(ctx, badAuth, core.ChatMessageWrite{ChatRef: "invalid", Body: "hi"}); err == nil {
			t.Fatal("expected invalid target refusal")
		}
		if calls != 0 {
			t.Fatalf("expected 0 HTTP calls, got %d", calls)
		}
	})

	t.Run("send owner mail and out of scope reads refused", func(t *testing.T) {
		c, err := openTestConnector(t, map[string]string{
			settingURL:   testBaseURL,
			settingToken: testToken,
		}, nil)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if _, err := c.SendOwnerMail(ctx, core.WriteAuthorization{}, core.OwnerMailWrite{}); err == nil {
			t.Fatal("expected unauthorized SendOwnerMail refusal")
		}
		if _, err := c.SendOwnerMail(ctx, authMail, core.OwnerMailWrite{Subject: "s", Text: "b"}); err == nil {
			t.Fatal("expected unsupported SendOwnerMail refusal")
		}
		if _, err := c.ReadMail(ctx, "mm:ch_1:p_1"); err == nil {
			t.Fatal("expected unsupported ReadMail refusal")
		}
		if _, err := c.ListAttachments(ctx, "mm:ch_1:p_1"); err == nil {
			t.Fatal("expected unsupported ListAttachments refusal")
		}
		if _, err := c.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "mm:ch_1:p_1", FileID: "f1"}); err == nil {
			t.Fatal("expected unsupported ReadAttachment refusal")
		}
	})

	t.Run("planned calls", func(t *testing.T) {
		c, err := openTestConnector(t, map[string]string{
			settingURL:   testBaseURL,
			settingToken: testToken,
		}, nil)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		val, ok := c.PlannedCalls(core.ChatTarget{Ref: "mm:ch_1:root_1"})
		if !ok || len(val.List) != 1 {
			t.Fatalf("expected 1 planned call, got ok=%v val=%+v", ok, val)
		}
		if _, ok := c.PlannedCalls(core.ChatTarget{Ref: "invalid"}); ok {
			t.Fatal("expected false for invalid target")
		}
	})
}
