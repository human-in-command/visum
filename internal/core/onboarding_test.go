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
	age, ok = OnboardingAgeDays("2026-10-21T11:00:00Z", onboardingNow)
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

func TestEvaluateOnboardingDeduplicatesStepsAcrossAccounts(t *testing.T) {
	sources := []OnboardingSource{
		{
			Account: "acct-a", Connector: "m365", CommissionedAt: "2026-10-18T10:00:00Z",
			Passes: 3, Messages: 20, InitialHistory: 10, PeopleToQualify: 5, GroupsToDecide: 2,
		},
		{
			Account: "acct-b", Connector: "gmail", CommissionedAt: "2026-10-19T10:00:00Z",
			Passes: 1, Messages: 10, InitialHistory: 5, PeopleToQualify: 3, GroupsToDecide: 0,
		},
		{
			Account: "acct-c", Connector: "imap", CommissionedAt: "2026-10-19T12:00:00Z",
			Passes: 0,
		},
	}
	for _, lang := range []string{"en", "fr"} {
		tr, err := NewTranslator(lang)
		if err != nil {
			t.Fatal(err)
		}
		block := EvaluateOnboarding(tr, sources, onboardingNow, "", OnboardingWindowDays)
		if block == nil || len(block.Sources) != 3 {
			t.Fatalf("%s: expected 3 pending sources, got %+v", lang, block)
		}
		if len(block.Lines) != 6 {
			t.Fatalf("%s: expected 3 headers + 3 deduplicated steps, got %d:\n%s",
				lang, len(block.Lines), strings.Join(block.Lines, "\n"))
		}
		joined := strings.Join(block.Lines, "\n")
		for _, cmd := range []string{"message show ID", "person trust", "follow set"} {
			if got := strings.Count(joined, cmd); got != 1 {
				t.Errorf("%s: expected %q once, got %d:\n%s", lang, cmd, got, joined)
			}
		}
		if !strings.Contains(block.Lines[3], "acct-a, acct-b") || strings.Contains(block.Lines[3], "acct-c") {
			t.Errorf("%s: history step accounts: %q", lang, block.Lines[3])
		}
		if !strings.Contains(block.Lines[4], "8") || !strings.Contains(block.Lines[4], "acct-a, acct-b") ||
			!strings.Contains(block.Lines[4], "person nature") {
			t.Errorf("%s: qualify step: %q", lang, block.Lines[4])
		}
		if !strings.Contains(block.Lines[5], "2") || !strings.Contains(block.Lines[5], "acct-a") ||
			strings.Contains(block.Lines[5], "acct-b") {
			t.Errorf("%s: groups step: %q", lang, block.Lines[5])
		}
	}
}
