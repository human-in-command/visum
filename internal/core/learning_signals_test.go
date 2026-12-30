package core

import (
	"testing"
	"time"
)

func TestLearningSignalKeysAndValidation(t *testing.T) {
	for _, tc := range []struct {
		key  string
		kind string
	}{
		{"rule:misfollowed:1", "rule:misfollowed"},
		{"rule", "rule"},
		{"confiance:alice", "confiance"},
		{"", ""},
	} {
		if got := LearningSignalKind(tc.key); got != tc.kind {
			t.Fatalf("LearningSignalKind(%q) = %q, want %q", tc.key, got, tc.kind)
		}
	}

	for _, tc := range []struct {
		key    string
		family string
		ok     bool
	}{
		{"confiance:alice", "confiance", true},
		{"  RULE:unused:9 ", "rule", true},
		{"fiche:bob", "fiche", true},
		{"unknown:x", "", false},
		{"nocolon", "", false},
		{"", "", false},
	} {
		trimmed, family, ok := ValidateLearningSignalKey(tc.key)
		if ok != tc.ok || family != tc.family {
			t.Fatalf("ValidateLearningSignalKey(%q) = (%q, %q, %v), want family=%q ok=%v", tc.key, trimmed, family, ok, tc.family, tc.ok)
		}
	}

	if !ValidateLearningPostponeDays(1) || ValidateLearningPostponeDays(0) || ValidateLearningPostponeDays(-2) {
		t.Fatal("ValidateLearningPostponeDays mismatch")
	}
	if !ValidateLearningCooldownDays(0) || !ValidateLearningCooldownDays(5) || ValidateLearningCooldownDays(-1) {
		t.Fatal("ValidateLearningCooldownDays mismatch")
	}

	ch, p, tp := int64(3), int64(7), int64(11)
	if got := LearningMandateKey(&ch, nil, &tp); got != "mandat:3:0:11" {
		t.Fatalf("LearningMandateKey got %q", got)
	}
	if got := LearningMandateKey(nil, &p, nil); got != "mandat:0:7:0" {
		t.Fatalf("LearningMandateKey got %q", got)
	}
}

func TestLearningSignalDatesAndMasking(t *testing.T) {
	until, err := LearningUntil("2026-04-01T12:00:00Z", 5)
	if err != nil || until != "2026-04-06T12:00:00Z" {
		t.Fatalf("LearningUntil got %q, %v", until, err)
	}
	if _, err := LearningUntil("not-a-date", 5); err == nil {
		t.Fatal("expected error for invalid LearningUntil timestamp")
	}

	before, err := learningBefore("2026-04-10T12:00:00Z", 24*time.Hour)
	if err != nil || before != "2026-04-09T12:00:00Z" {
		t.Fatalf("learningBefore got %q, %v", before, err)
	}
	if _, err := learningBefore("bad", time.Hour); err == nil {
		t.Fatal("expected error for invalid learningBefore timestamp")
	}

	future := "2026-04-15T12:00:00Z"
	past := "2026-04-01T12:00:00Z"
	bad := "not-a-date"
	now := "2026-04-10T12:00:00Z"
	for _, tc := range []struct {
		name     string
		tracking *LearningSignalTracking
		want     bool
	}{
		{"nil tracking", nil, false},
		{"ignored always masked", &LearningSignalTracking{State: LearningStateIgnored}, true},
		{"issued without until", &LearningSignalTracking{State: LearningStateIssued}, false},
		{"postponed bad until", &LearningSignalTracking{State: LearningStatePostponed, Until: &bad}, false},
		{"postponed future", &LearningSignalTracking{State: LearningStatePostponed, Until: &future}, true},
		{"issued past", &LearningSignalTracking{State: LearningStateIssued, Until: &past}, false},
		{"unknown state", &LearningSignalTracking{State: "other", Until: &future}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := LearningSignalMasked(tc.tracking, now); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
	if LearningSignalMasked(&LearningSignalTracking{State: LearningStateIssued, Until: &future}, "bad-now") {
		t.Fatal("invalid nowISO should not mask")
	}

	if !LearningMaintenanceDue("", now, 3) {
		t.Fatal("empty lastISO should be due")
	}
	if LearningMaintenanceDue("bad", now, 3) || LearningMaintenanceDue("2026-04-01T12:00:00Z", "bad", 3) {
		t.Fatal("invalid instants should not be due")
	}
	if !LearningMaintenanceDue("2026-04-07T12:00:00Z", now, 3) {
		t.Fatal("exact interval should be due")
	}
	if LearningMaintenanceDue("2026-04-08T12:00:00Z", now, 3) {
		t.Fatal("inside interval should not be due")
	}
}

func TestLearningSignalHelpersSelectionAndProactiveBlock(t *testing.T) {
	if got := *learningIntPtr(4); got != 4 {
		t.Fatalf("learningIntPtr got %d", got)
	}
	if got := *learningStringPtr("ok"); got != "ok" {
		t.Fatalf("learningStringPtr got %q", got)
	}

	future := "2026-04-20T00:00:00Z"
	now := "2026-04-10T00:00:00Z"
	signals := []LearningSignal{
		{Key: "sujet:beta", Family: "sujet", Score: 10},
		{Key: "confiance:alice", Family: "confiance", Score: 20},
		{Key: "confiance:bob", Family: "confiance", Score: 20},
		{Key: "fiche:charlie", Family: "fiche", Score: 5},
		{Key: "custom:delta", Family: "sujet", Score: 1},
	}
	tracking := map[string]LearningSignalTracking{
		"fiche:charlie": {State: LearningStatePostponed, Until: &future},
	}

	sel := SelectLearningSignals(signals, tracking, now, 0, "", true)
	if len(sel.Active) != 4 || len(sel.Masked) != 1 || len(sel.Selection) != 5 {
		t.Fatalf("unexpected selection counts: active=%d masked=%d sel=%d", len(sel.Active), len(sel.Masked), len(sel.Selection))
	}
	if sel.ByFamily["confiance"] != 2 || sel.ByFamily["sujet"] != 2 {
		t.Fatalf("unexpected family counts: %+v", sel.ByFamily)
	}

	onlySujet := SelectLearningSignals(signals, tracking, now, 1, "sujet", false)
	if len(onlySujet.Active) != 2 || len(onlySujet.Selection) != 1 || onlySujet.Selection[0].Key != "sujet:beta" {
		t.Fatalf("unexpected filtered selection: %+v", onlySujet)
	}

	notDue := LearningProactiveBlockFor(sel, "2026-04-09T00:00:00Z", nil, now, 3, nil)
	if notDue.Due || len(notDue.Signals) != 0 || notDue.Instruction != nil {
		t.Fatalf("expected non-due block without signals: %+v", notDue)
	}

	emptyBlock := LearningProactiveBlockFor(LearningSelection{}, "", nil, now, 3, nil)
	if emptyBlock.Due || emptyBlock.ByFamily == nil {
		t.Fatalf("expected non-due empty block with initialized ByFamily: %+v", emptyBlock)
	}

	dueBlock := LearningProactiveBlockFor(sel, "", nil, now, 3, nil)
	if !dueBlock.Due || len(dueBlock.Signals) != 5 || dueBlock.Instruction == nil || dueBlock.See == "" {
		t.Fatalf("unexpected due block: %+v", dueBlock)
	}

	tr := translatorOrEnglish(nil)
	both := learningActivitySummary(LearningPerson{Messages: 5, Preflights: 3}, 30, tr)
	if both == "" {
		t.Fatal("expected non-empty activity summary")
	}
	idle := learningActivitySummary(LearningPerson{}, 30, tr)
	if idle == "" || idle == both {
		t.Fatalf("unexpected idle activity summary: %q", idle)
	}
}
