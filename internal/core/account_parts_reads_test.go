// What the levels of an account change in reading: refusals, health and gaps. Pure.

package core

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRequireLevelNamesTheKeyAndTheWayOut(t *testing.T) {
	f := partsFile(t, "[compte.alpha]\nprovider = m365\nmail = draft\n")
	err := RequireLevel(f, "m365", PartMail, LevelSend, englishTranslator(t))
	var refusal *AppError
	if !errors.As(err, &refusal) || refusal.Code != CodePartLevel || refusal.Exit() != ExitGuardrail {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(refusal.Fix, "[compte.alpha] mail") || !strings.Contains(refusal.Fix, "--draft") {
		t.Errorf("fix %q", refusal.Fix)
	}
	if err := RequireLevel(f, "m365", PartMail, LevelDraft, englishTranslator(t)); err != nil {
		t.Errorf("a draft is allowed: %v", err)
	}
	if err := RequireLevel(f, "gmail", PartMail, LevelSend, englishTranslator(t)); err != nil {
		t.Errorf("no level holds for gmail: %v", err)
	}
}

func TestAPartThatIsOffIsNeitherStaleNorMissing(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	mailOnly := []HealthStream{{Label: "m365", Statuses: []string{""}, LastGoodAt: ToUTCISO(now.Add(-time.Minute))}}
	for name, one := range map[string]struct {
		parts   AccountParts
		streams []HealthStream
		reasons []string
	}{
		"no key, no chat pass":   {AccountParts{}, mailOnly, []string{HealthReasonNeverCollected}},
		"chat off, no chat pass": {AccountParts{Chat: LevelOff}, mailOnly, []string{}},
		"old failures of a chat that is off": {AccountParts{Chat: LevelOff}, append(slices.Clone(mailOnly),
			HealthStream{Label: "m365:teams", Statuses: []string{"external: x", "external: x", "external: x"}}), []string{}},
		"everything off": {AccountParts{Mail: LevelOff, Calendar: LevelOff, Chat: LevelOff}, nil, []string{}},
	} {
		got := EvaluateAccountHealth(HealthAccountInput{Account: "alpha", Provider: "m365", Streams: one.streams,
			Parts: one.parts}, now, 60)
		if !slices.Equal(got.Reasons, one.reasons) {
			t.Errorf("%s: %v, want %v", name, got.Reasons, one.reasons)
		}
	}
	gaps := []RecordedGap{{Connector: "m365", Channel: "19:a@thread.v2"}, {Connector: "imap", Channel: "INBOX"}}
	f := partsFile(t, "[compte.alpha]\nprovider = m365\nchat = off\n")
	if got := GapsOfReadParts(f, gaps); len(got) != 1 || got[0].Connector != "imap" {
		t.Errorf("got %+v", got)
	}
	broken := partsFile(t, "[compte.alpha]\nprovider = m365\nchat = nothing\n")
	if got := GapsOfReadParts(broken, gaps); len(got) != 2 {
		t.Errorf("a configuration that cannot be read hides no gap: %+v", got)
	}
}
