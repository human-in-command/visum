// Pure offline unit tests for reactions_write.go: the authorization gate comes first, ENVOI=direct is required, and
// one POST /message/{id}/reaction leaves with its idempotency key — or nothing leaves at all.
package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// reactionAuth issues an authorization confirmed for one reaction on Nadia's chat.
func reactionAuth(t *testing.T) core.WriteAuthorization {
	t.Helper()
	authorization, err := contracttest.Authorize(core.PreflightActionReaction, "wa:"+testNadiaJID)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	return authorization
}

// countingTransport counts the calls that left, and keeps the last request seen.
type countingTransport struct {
	calls int
	last  *http.Request
	body  string
}

func (c *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.calls++
	c.last = req
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	c.body = string(raw)
	return jsonHTTPResponse(http.StatusOK, map[string]any{"success": true}), nil
}

// TestReactUnauthorizedPreflight: an authorization the core never issued refuses before any HTTP call.
func TestReactUnauthorizedPreflight(t *testing.T) {
	transport := &countingTransport{}
	connector, err := openWithTransport(t, baseSettings(), transport, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_, err = connector.React(context.Background(), core.WriteAuthorization{},
		core.ReactionWrite{ChatRef: "wa:" + testNadiaJID, MessageRef: "wa:WAMSG101", Reaction: "like"})
	if err == nil {
		t.Fatal("expected a guardrail refusal")
	}
	var refusals *core.RefusalsError
	if !errors.As(err, &refusals) {
		t.Fatalf("expected *core.RefusalsError, got %T: %v", err, err)
	}
	if code := refusals.Block().Code; code != core.CodePreflightMissing {
		t.Fatalf("unexpected refusal code: %q", code)
	}
	if transport.calls != 0 {
		t.Fatalf("expected 0 HTTP calls on refusal, got %d", transport.calls)
	}
}

// TestReactENVOINotDirect: without ENVOI=direct nothing leaves, authorization or not.
func TestReactENVOINotDirect(t *testing.T) {
	transport := &countingTransport{}
	settings := baseSettings()
	settings["ENVOI"] = "brouillon"
	connector, err := openWithTransport(t, settings, transport, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_, err = connector.React(context.Background(), reactionAuth(t),
		core.ReactionWrite{ChatRef: "wa:" + testNadiaJID, MessageRef: "wa:WAMSG101", Reaction: "like"})
	if err == nil {
		t.Fatal("expected a refusal when ENVOI != direct")
	}
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
		t.Fatalf("unexpected error: %v", err)
	}
	if transport.calls != 0 {
		t.Fatalf("expected 0 HTTP calls when ENVOI != direct, got %d", transport.calls)
	}
}

// TestReactSuccess: one POST per reaction, with the JID, the emoji, and the idempotency key.
func TestReactSuccess(t *testing.T) {
	for _, test := range []struct {
		name      string
		remove    bool
		wantEmoji string
	}{
		{name: "set", wantEmoji: "\U0001F44D"},
		{name: "remove", remove: true, wantEmoji: ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			transport := &countingTransport{}
			connector, err := openWithTransport(t, baseSettings(), transport, nil)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			receipt, err := connector.React(context.Background(), reactionAuth(t), core.ReactionWrite{
				ChatRef:    "wa:" + testNadiaJID,
				MessageRef: "wa:WAMSG101",
				Reaction:   "like",
				Remove:     test.remove,
			})
			if err != nil {
				t.Fatalf("react: %v", err)
			}
			if transport.calls != 1 {
				t.Fatalf("expected 1 HTTP call, got %d", transport.calls)
			}
			req := transport.last
			if req.Method != http.MethodPost {
				t.Fatalf("expected POST, got %s", req.Method)
			}
			if want := "/message/" + wire.QuotePath("WAMSG101") + "/reaction"; req.URL.EscapedPath() != want {
				t.Fatalf("unexpected path: %q, want %q", req.URL.EscapedPath(), want)
			}
			var payload map[string]string
			if err := json.Unmarshal([]byte(transport.body), &payload); err != nil {
				t.Fatalf("decode payload %q: %v", transport.body, err)
			}
			if payload["phone"] != testNadiaJID || payload["emoji"] != test.wantEmoji {
				t.Fatalf("unexpected payload: %+v", payload)
			}
			if req.Header.Get("Idempotency-Key") == "" {
				t.Fatal("missing Idempotency-Key header")
			}
			if req.Header.Get("X-Device-Id") != testDeviceID {
				t.Fatalf("missing X-Device-Id header: %+v", req.Header)
			}
			if receipt.Status != http.StatusOK || receipt.MessageRef != "wa:WAMSG101" {
				t.Fatalf("unexpected receipt: %+v", receipt)
			}
		})
	}
}

// TestReactFailures: a 5xx or a lost connection leaves the write uncertain, a 4xx proves it never left.
func TestReactFailures(t *testing.T) {
	for _, test := range []struct {
		name     string
		respond  func(*http.Request) (*http.Response, error)
		wantCode string
	}{
		{
			name:     "server error",
			respond:  func(*http.Request) (*http.Response, error) { return jsonHTTPResponse(500, map[string]any{}), nil },
			wantCode: core.CodeWriteUncertain,
		},
		{
			name: "transport error",
			respond: func(*http.Request) (*http.Response, error) {
				return nil, errors.New("connection reset")
			},
			wantCode: core.CodeWriteUncertain,
		},
		{
			name:     "client error",
			respond:  func(*http.Request) (*http.Response, error) { return jsonHTTPResponse(400, map[string]any{}), nil },
			wantCode: core.CodeExternal,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			connector, err := openWithTransport(t, baseSettings(), stubRoundTripper(test.respond), nil)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			_, err = connector.React(context.Background(), reactionAuth(t), core.ReactionWrite{
				ChatRef: "wa:" + testNadiaJID, MessageRef: "wa:WAMSG101", Reaction: "like",
			})
			var ce *core.ConnectorError
			if !errors.As(err, &ce) || ce.Code != test.wantCode {
				t.Fatalf("expected %s, got %v", test.wantCode, err)
			}
		})
	}
}

func TestReactNormalizeReaction(t *testing.T) {
	connector, err := openWithTransport(t, baseSettings(), contracttest.NewTape(), nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	var appErr *core.AppError

	// An empty reaction is a usage error.
	if _, err := connector.NormalizeReaction(""); err == nil {
		t.Fatal("empty should fail")
	} else if !errors.As(err, &appErr) || appErr.Code != codeUsage {
		t.Fatalf("empty: got %T %v", err, err)
	}

	// Unknown ASCII names are refused with the known ones.
	if _, err := connector.NormalizeReaction("foo"); err == nil {
		t.Fatal("unknown should fail")
	} else if !errors.As(err, &appErr) || appErr.Code != codeUsage || !strings.Contains(err.Error(), reactionNames) {
		t.Fatalf("unknown: got %T %v", err, err)
	}

	// An emoji sequence longer than eight runes is refused.
	if _, err := connector.NormalizeReaction(strings.Repeat("\U0001F44D", 9)); err == nil {
		t.Fatal("overlong emoji should fail")
	} else if !errors.As(err, &appErr) || appErr.Code != codeUsage {
		t.Fatalf("overlong emoji: got %T %v", err, err)
	}

	// A lone ASCII letter is not an emoji.
	if _, err := connector.NormalizeReaction("a"); err == nil {
		t.Fatal("lone ASCII should fail")
	} else if !errors.As(err, &appErr) || appErr.Code != codeUsage {
		t.Fatalf("lone ASCII: got %T %v", err, err)
	}

	// A name becomes its emoji, and an emoji passes as it is.
	if got, err := connector.NormalizeReaction("laugh"); err != nil || got != "\U0001F606" {
		t.Fatalf("normalize laugh: got %q %v", got, err)
	}
	for _, name := range []string{"like", "heart", "laugh", "surprised", "sad", "angry"} {
		got, err := connector.NormalizeReaction(name)
		if err != nil || got != reactionEmojis[name] {
			t.Errorf("alias %q: got %q %v, want %q", name, got, err, reactionEmojis[name])
		}
	}
	if got, err := connector.NormalizeReaction(" \U0001F44D "); err != nil || got != "\U0001F44D" {
		t.Fatalf("emoji as it is: got %q %v", got, err)
	}
	// A keycap is the one emoji that starts with ASCII.
	if got, err := connector.NormalizeReaction("1\u20e3"); err != nil || got != "1\u20e3" {
		t.Fatalf("keycap: got %q %v", got, err)
	}
}
