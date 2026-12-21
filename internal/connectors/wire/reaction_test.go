// Pure tests of the shared reaction normalizer: names, literal emoji, keycaps, joined sequences and every refusal.

package wire

import (
	"errors"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func testTranslator(t *testing.T) *core.Translator {
	t.Helper()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	return tr
}

func TestNormalizeReactionAccepts(t *testing.T) {
	tr := testTranslator(t)
	for text, want := range map[string]string{
		"like":          "\U0001F44D",
		" Heart ":       "\u2764\uFE0F",
		"laugh":         "\U0001F606",
		"surprised":     "\U0001F62E",
		"SAD":           "\U0001F622",
		"angry":         "\U0001F620",
		"🎉":             "🎉",
		" \U0001F44D ":  "\U0001F44D",    // trimmed
		"1\u20e3":       "1\u20e3",       // keycap
		"1\ufe0f\u20e3": "1\ufe0f\u20e3", // keycap with variation selector
		"\U0001F468\u200d\U0001F469\u200d\U0001F467\u200d\U0001F466": "\U0001F468\u200d\U0001F469\u200d\U0001F467\u200d\U0001F466", // joiner sequence
	} {
		got, err := NormalizeReaction(tr, text)
		if err != nil || got != want {
			t.Errorf("NormalizeReaction(%q) = (%q, %v), want (%q, nil)", text, got, err, want)
		}
	}
}

func TestNormalizeReactionRefuses(t *testing.T) {
	tr := testTranslator(t)
	for _, text := range []string{"", "   ", "great", "a", "1", "👍!", "1👍", "é", "🎉 🎉", "√", "🎉\u200d√"} {
		got, err := NormalizeReaction(tr, text)
		if err == nil {
			t.Errorf("NormalizeReaction(%q) = %q, want a refusal", text, got)
			continue
		}
		var appErr *core.AppError
		if !errors.As(err, &appErr) || appErr.Code != "usage" {
			t.Errorf("NormalizeReaction(%q) error = %T %v, want an AppError of code usage", text, err, err)
		}
	}
	if _, err := NormalizeReaction(tr, "🎉🎉🎉🎉🎉🎉🎉🎉🎉"); err == nil {
		t.Error("a sequence longer than eight runes should be refused")
	}
}

func TestNormalizeReactionRefusalWording(t *testing.T) {
	tr := testTranslator(t)
	_, err := NormalizeReaction(tr, "great")
	if err == nil || !strings.Contains(err.Error(), ReactionNames) {
		t.Fatalf("an unknown name should name the known ones: %v", err)
	}
}
