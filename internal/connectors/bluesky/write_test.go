package bluesky

import (
	"context"
	"errors"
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

func TestWriteGuardsUncertaintyAndPlannedCalls(t *testing.T) {
	ctx := context.Background()
	authChat, err := contracttest.Authorize(core.PreflightActionMessage, "bsky:c1")
	if err != nil {
		t.Fatalf("authorize chat: %v", err)
	}
	authReply, err := contracttest.Authorize(core.PreflightActionMessage, "bsky:c1:m_root")
	if err != nil {
		t.Fatalf("authorize reply: %v", err)
	}
	authMail, err := contracttest.Authorize(core.PreflightActionMail, core.WriteOwnerMailRef)
	if err != nil {
		t.Fatalf("authorize mail: %v", err)
	}

	t.Run("send disabled when ENVOI absent or draft", func(t *testing.T) {
		for _, mode := range []string{"", "brouillon"} {
			calls := 0
			c, err := openTestConnector(t, map[string]string{
				settingHandle:      testHandle,
				settingAppPassword: testAppPassword,
				settingPDSURL:      testBaseURL,
				settingSendMode:    mode,
			}, stubRoundTripper(func(*http.Request) (*http.Response, error) {
				calls++
				return jsonResponse(http.StatusOK, `{}`), nil
			}))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			_, err = c.SendChat(ctx, authChat, core.ChatMessageWrite{ChatRef: "bsky:c1", Body: "Hello"})
			if err == nil || calls != 0 || core.WriteMayHaveLeft(err) {
				t.Fatalf("mode %q: expected certain refusal with 0 calls, got err=%v calls=%d", mode, err, calls)
			}
		}
	})

	t.Run("html images oversize and invalid target refused", func(t *testing.T) {
		calls := 0
		c, err := openTestConnector(t, map[string]string{
			settingHandle:      testHandle,
			settingAppPassword: testAppPassword,
			settingPDSURL:      testBaseURL,
			settingSendMode:    directSendValue,
		}, stubRoundTripper(func(*http.Request) (*http.Response, error) {
			calls++
			return jsonResponse(http.StatusOK, `{}`), nil
		}))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if _, err := c.SendChat(ctx, authChat, core.ChatMessageWrite{ChatRef: "bsky:c1", Body: "hi", HTML: true}); err == nil {
			t.Fatal("expected HTML refusal")
		}
		if _, err := c.SendChat(ctx, authChat, core.ChatMessageWrite{
			ChatRef: "bsky:c1",
			Body:    "hi",
			Images:  []core.OutgoingFile{{Name: "a.png", Content: []byte("x")}},
		}); err == nil {
			t.Fatal("expected images refusal")
		}
		if _, err := c.SendChat(ctx, authChat, core.ChatMessageWrite{
			ChatRef: "bsky:c1",
			Body:    strings.Repeat("x", MaxTextRunes+1),
		}); err == nil {
			t.Fatal("expected oversize runes refusal")
		}
		if _, err := c.SendChat(ctx, authChat, core.ChatMessageWrite{
			ChatRef: "bsky:c1",
			Body:    strings.Repeat("é", MaxTextBytes),
		}); err == nil {
			t.Fatal("expected oversize bytes refusal")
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

	t.Run("createSession failure before send is certain", func(t *testing.T) {
		c, err := openTestConnector(t, map[string]string{
			settingHandle:      testHandle,
			settingAppPassword: testAppPassword,
			settingPDSURL:      testBaseURL,
			settingSendMode:    directSendValue,
		}, stubRoundTripper(func(*http.Request) (*http.Response, error) {
			return jsonResponse(http.StatusServiceUnavailable, `{}`), nil
		}))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		_, err = c.SendChat(ctx, authChat, core.ChatMessageWrite{ChatRef: "bsky:c1", Body: "Hello"})
		if err == nil || core.WriteMayHaveLeft(err) {
			t.Fatalf("expected certain error on createSession 503, got %v", err)
		}
	})

	t.Run("sendMessage never retries ExpiredToken and 503 is WriteUncertain", func(t *testing.T) {
		sendCalls := 0
		c, err := openTestConnector(t, map[string]string{
			settingHandle:      testHandle,
			settingAppPassword: testAppPassword,
			settingPDSURL:      testBaseURL,
			settingSendMode:    directSendValue,
		}, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, createSessionNSID) {
				return jsonResponse(http.StatusOK, `{"accessJwt":"`+testAccessJWT+`","refreshJwt":"`+testRefreshJWT+`","handle":"`+testHandle+`","did":"`+testOwnerDID+`"}`), nil
			}
			sendCalls++
			if sendCalls == 1 {
				return jsonResponse(http.StatusBadRequest, `{"error":"ExpiredToken","message":"expired"}`), nil
			}
			return jsonResponse(http.StatusServiceUnavailable, `{}`), nil
		}))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		_, err = c.SendChat(ctx, authReply, core.ChatMessageWrite{ChatRef: "bsky:c1:m_root", Body: "Reply"})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired || core.WriteMayHaveLeft(err) || sendCalls != 1 {
			t.Fatalf("expected single-call CodeAuthRequired (certain), got err=%v calls=%d", err, sendCalls)
		}

		_, err = c.SendChat(ctx, authReply, core.ChatMessageWrite{ChatRef: "bsky:c1:m_root", Body: "Reply"})
		if !errors.As(err, &ce) || ce.Code != core.CodeWriteUncertain || !core.WriteMayHaveLeft(err) || sendCalls != 2 {
			t.Fatalf("expected CodeWriteUncertain on 503, got err=%v calls=%d", err, sendCalls)
		}
	})

	t.Run("send owner mail and out of scope reads refused", func(t *testing.T) {
		c, err := openTestConnector(t, map[string]string{
			settingHandle:      testHandle,
			settingAppPassword: testAppPassword,
			settingPDSURL:      testBaseURL,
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
		if _, err := c.ReadMail(ctx, "bsky:c1:m1"); err == nil {
			t.Fatal("expected unsupported ReadMail refusal")
		}
		if _, err := c.ListAttachments(ctx, "bsky:c1:m1"); err == nil {
			t.Fatal("expected unsupported ListAttachments refusal")
		}
		if _, err := c.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "bsky:c1:m1", FileID: "f1"}); err == nil {
			t.Fatal("expected unsupported ReadAttachment refusal")
		}
	})

	t.Run("planned calls", func(t *testing.T) {
		c, err := openTestConnector(t, map[string]string{
			settingHandle:      testHandle,
			settingAppPassword: testAppPassword,
			settingPDSURL:      testBaseURL,
		}, nil)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		val, ok := c.PlannedCalls(core.ChatTarget{Ref: "bsky:c1:m_root"})
		if !ok || len(val.List) != 1 {
			t.Fatalf("expected 1 planned call, got ok=%v val=%+v", ok, val)
		}
		if _, ok := c.PlannedCalls(core.ChatTarget{Ref: "invalid"}); ok {
			t.Fatal("expected false for invalid target")
		}
	})
}
