// Pure unit tests of the onboarding verdict (ported from tests/test_mise_en_service.py): a fresh
// source with measured work remaining prompts, once the work is done or the window passed, never.
package core

import (
	"strings"
	"testing"
	"time"
)

var onboardingNow = time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)

func TestSystemFromLabelAndAge(t *testing.T) {
	if got, ok := SystemFromLabel("m365:teams"); !ok || got != "m365" {
		t.Fatalf("folded label: %q %v", got, ok)
	}
	if _, ok := SystemFromLabel(""); ok {
		t.Fatal("empty label has no system")
	}
	age, ok := OnboardingAgeDays("2026-10-19T11:00:00Z", onboardingNow)
	if !ok || age != 0 {
		t.Fatalf("23 hours is 0 whole days, got %d %v", age, ok)
	}
	age, ok = OnboardingAgeDays("2026-10-21T11:00:00Z", onboardingNow) // in the future: skew reads negative
	if !ok || age != -2 {
		t.Fatalf("negative age floors like Python, got %d %v", age, ok)
	}
}

func TestEvaluateOnboardingPendingSource(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	source := OnboardingSource{
		Account: "fx-m365", Connector: "m365", CommissionedAt: "2026-10-18T10:00:00Z",
		Passes: 3, Messages: 12, InitialHistory: 4, PeopleToQualify: 2,
	}
	if !SourceInOnboarding(source, onboardingNow, OnboardingWindowDays) {
		t.Fatal("fresh source with contacts to qualify is pending")
	}
	block := EvaluateOnboarding(tr, []OnboardingSource{source}, onboardingNow, "", OnboardingWindowDays)
	if block == nil || block.State != OnboardingState || block.Virgin {
		t.Fatalf("block: %+v", block)
	}
	joined := strings.Join(block.Lines, "\n")
	if !strings.Contains(joined, "fx-m365") || !strings.Contains(joined, "2026-10-18") {
		t.Fatalf("lines name the source and its date:\n%s", joined)
	}
	done := source
	done.PeopleToQualify = 0
	if EvaluateOnboarding(tr, []OnboardingSource{done}, onboardingNow, "", OnboardingWindowDays) != nil {
		t.Fatal("once the work is done the prompt disappears")
	}
	old := source
	old.CommissionedAt = "2026-08-01T10:00:00Z"
	if EvaluateOnboarding(tr, []OnboardingSource{old}, onboardingNow, "", OnboardingWindowDays) != nil {
		t.Fatal("past the window nothing prompts")
	}
	noPass := source
	noPass.Passes = 0
	noPass.PeopleToQualify = 0
	if EvaluateOnboarding(tr, []OnboardingSource{noPass}, onboardingNow, "", OnboardingWindowDays) == nil {
		t.Fatal("configured but never collected is pending")
	}
}

func TestEvaluateOnboardingVirginDatabase(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	block := EvaluateOnboarding(tr, nil, onboardingNow, "2026-10-19T10:00:00Z", OnboardingWindowDays)
	if block == nil || !block.Virgin || len(block.Lines) != 2 {
		t.Fatalf("virgin block: %+v", block)
	}
	if EvaluateOnboarding(tr, nil, onboardingNow, "2026-08-01T10:00:00Z", OnboardingWindowDays) != nil {
		t.Fatal("an old virgin database prompts nothing")
	}
}
