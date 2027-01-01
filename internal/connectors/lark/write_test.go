package lark

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestWriteGuardsDisabledAndFailureClassification(t *testing.T) {
	token := storedToken(time.Hour)
	auth, err := contracttest.Authorize(core.PreflightActionMessage, "lk:oc_chat_1")
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}

	t.Run("direct send disabled refuses with zero HTTP calls", func(t *testing.T) {
		calls := 0
		cfg := map[string]string{settingClientID: testClientID, settingClientSecret: testClientSecret}
		c, _ := openTestConnector(t, cfg, &token, stubRoundTripper(func(*http.Request) (*http.Response, error) {
			calls++
			return jsonResponse(http.StatusOK, map[string]any{"code": 0}), nil
		}))
		_, err := c.SendChat(context.Background(), auth, core.ChatMessageWrite{
			ChatRef: "lk:oc_chat_1",
			Body:    "Hello",
		})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeExternal || !strings.Contains(ce.Reason, "SEND_MODE=direct") || calls != 0 {
			t.Fatalf("expected send_disabled with 0 calls, got err=%v calls=%d", err, calls)
		}
		if core.WriteMayHaveLeft(err) {
			t.Fatal("disabled send must be certain failure")
		}
	})

	t.Run("HTML, images, empty body, overlong body, and mention tags refused with zero HTTP calls", func(t *testing.T) {
		calls := 0
		c, _ := openTestConnector(t, baseSettings(), &token, stubRoundTripper(func(*http.Request) (*http.Response, error) {
			calls++
			return jsonResponse(http.StatusOK, map[string]any{"code": 0}), nil
		}))
		for _, msg := range []core.ChatMessageWrite{
			{ChatRef: "lk:oc_chat_1", Body: "<p>hi</p>", HTML: true},
			{ChatRef: "lk:oc_chat_1", Body: "hi", Images: []core.OutgoingFile{{Name: "a.png", Content: []byte("x")}}},
			{ChatRef: "lk:oc_chat_1", Body: "   "},
			{ChatRef: "lk:oc_chat_1", Body: strings.Repeat("a", MaxTextRunes+1)},
			{ChatRef: "lk:oc_chat_1", Body: `<at user_id="all"></at>`},
			{ChatRef: "lk:oc_chat_1", Body: `hello <AT user_id="ou_1">Alex</AT>`},
			{ChatRef: "lk:oc_chat_1", Body: "<at\nuser_id=\"all\"></at>"},
			{ChatRef: "lk:oc_chat_1", Body: "<at>all</at>"},
		} {
			_, err := c.SendChat(context.Background(), auth, msg)
			if err == nil || calls != 0 || core.WriteMayHaveLeft(err) {
				t.Fatalf("expected certain refusal with 0 calls for %+v, got err=%v calls=%d", msg, err, calls)
			}
		}
	})

	t.Run("text that only resembles a mention tag is sent", func(t *testing.T) {
		calls := 0
		c, _ := openTestConnector(t, baseSettings(), &token, stubRoundTripper(func(*http.Request) (*http.Response, error) {
			calls++
			return jsonResponse(http.StatusOK, map[string]any{"code": 0, "data": map[string]any{"message_id": "om_sent"}}), nil
		}))
		_, err := c.SendChat(context.Background(), auth, core.ChatMessageWrite{
			ChatRef: "lk:oc_chat_1",
			Body:    "see <attachment> and meet @ 5 < at noon",
		})
		if err != nil || calls != 1 {
			t.Fatalf("expected one send, got err=%v calls=%d", err, calls)
		}
	})

	t.Run("Lark application code != 0 is certain failure, never write_uncertain", func(t *testing.T) {
		c, _ := openTestConnector(t, baseSettings(), &token, stubRoundTripper(func(*http.Request) (*http.Response, error) {
			return jsonResponse(http.StatusOK, map[string]any{"code": 230001, "msg": "invalid chat"}), nil
		}))
		_, err := c.SendChat(context.Background(), auth, core.ChatMessageWrite{
			ChatRef: "lk:oc_chat_1",
			Body:    "Hello",
		})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code == core.CodeWriteUncertain || core.WriteMayHaveLeft(err) {
			t.Fatalf("expected certain failure for Lark code != 0, got %v", err)
		}
	})

	t.Run("HTTP 5xx is write_uncertain and never retried", func(t *testing.T) {
		calls := 0
		c, _ := openTestConnector(t, baseSettings(), &token, stubRoundTripper(func(*http.Request) (*http.Response, error) {
			calls++
			return jsonResponse(http.StatusBadGateway, map[string]any{}), nil
		}))
		_, err := c.SendChat(context.Background(), auth, core.ChatMessageWrite{
			ChatRef: "lk:oc_chat_1",
			Body:    "Hello",
		})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeWriteUncertain || !core.WriteMayHaveLeft(err) || calls != 1 {
			t.Fatalf("expected single-shot write_uncertain, got err=%v calls=%d", err, calls)
		}
	})

	t.Run("SendOwnerMail checks Permit first then refuses unsupported", func(t *testing.T) {
		c, _ := openTestConnector(t, baseSettings(), &token, nil)
		_, err := c.SendOwnerMail(context.Background(), core.WriteAuthorization{}, core.OwnerMailWrite{Subject: "s", Text: "t"})
		var refusal *core.RefusalsError
		if !errors.As(err, &refusal) || refusal.Exit() != core.ExitGuardrail {
			t.Fatalf("expected guardrail refusal without auth, got %v", err)
		}
		mailAuth, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteOwnerMailRef)
		_, err = c.SendOwnerMail(context.Background(), mailAuth, core.OwnerMailWrite{Subject: "s", Text: "t"})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
			t.Fatalf("expected unsupported ConnectorError, got %v", err)
		}
	})

	t.Run("idempotencyUUID always <= 50 ASCII chars and deterministic", func(t *testing.T) {
		short := idempotencyUUID("PF-1", "lk:oc_chat_1")
		long := idempotencyUUID(strings.Repeat("PF-LONG-", 10), "lk:oc_chat_1")
		if len(short) > maxLarkUUIDLen || len(long) > maxLarkUUIDLen {
			t.Fatalf("UUID exceeded 50 chars: short=%d long=%d", len(short), len(long))
		}
		if long != idempotencyUUID(strings.Repeat("PF-LONG-", 10), "lk:oc_chat_1") {
			t.Fatal("idempotencyUUID is not deterministic")
		}
		if !strings.HasPrefix(long, "visum-") || len(long) != 38 {
			t.Fatalf("unexpected fallback UUID format: %q", long)
		}
	})
}
