// Pure offline unit tests for reactions_write.go, using existing openWithTransport / stubRoundTripper / jsonHTTPResponse helpers.
package whatsapp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestReactUnauthorizedPreflight(t *testing.T) {
	cfg := contracttest.NoConfig{}
	connector, err := openWithTransport(t, baseSettings(), contracttest.NewTape(), cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = connector }()
	_, err = connector.React(context.Background(), core.WriteAuthorization{}, core.ReactionWrite{ChatRef: "wa:W1", Reaction: "like", Remove: false})
	if err == nil {
		t.Fatal("expected preflight refusal")
	}
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != codeUsage {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestReactENVOINotDirect(t *testing.T) {
	cfg := contracttest.NoConfig{}
	connector, err := openWithTransport(t, baseSettings(), contracttest.NewTape(), cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = connector }()
	_, err = connector.React(context.Background(), core.WriteAuthorization{}, core.ReactionWrite{ChatRef: "wa:W1", Reaction: "heart", Remove: false})
	if err == nil {
		t.Fatal("expected rejection when ENVOI != direct")
	}
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestReactNormalizeReaction(t *testing.T) {
	cfg := contracttest.NoConfig{}
	connector, err := openWithTransport(t, baseSettings(), contracttest.NewTape(), cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = connector }()
	var ce *core.ConnectorError

	// empty text
	if _, err := connector.NormalizeReaction(""); err == nil {
		t.Fatal("empty should fail")
	} else if !errors.As(err, &ce) || ce.Code != codeUsage {
		t.Fatalf("empty: got %v", err)
	}

	// unknown ASCII
	if _, err := connector.NormalizeReaction("foo"); err == nil {
		t.Fatal("unknown should fail")
	} else if !errors.As(err, &ce) || ce.Code != codeUsage {
		t.Fatalf("unknown: got %v", err)
	}

	// overlong (>8 rune count)
	if _, err := connector.NormalizeReaction(strings.Repeat("a", 9)); err == nil {
		t.Fatal("overlong should fail")
	} else if !errors.As(err, &ce) || ce.Code != codeUsage {
		t.Fatalf("overlong: got %v", err)
	}

	// valid emoji
	got, err := connector.NormalizeReaction("laugh")
	if err != nil || got != "\U0001F606" {
		t.Fatalf("normalize laugh: got %q %v", got, err)
	}

	// standard ASCII aliases
	for _, name := range []string{"like", "heart", "laugh", "surprised", "sad", "angry"} {
		got, err := connector.NormalizeReaction(name)
		if err != nil || got != reactionEmojis[strings.ToLower(name)] {
			t.Errorf("alias %q: got %q %v, want %q", name, got, err, reactionEmojis[strings.ToLower(name)])
		}
	}
}
