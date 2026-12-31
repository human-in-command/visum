package core

import (
	"slices"
	"testing"
)

func TestTopicScopeChangeRequiresApproval(t *testing.T) {
	for _, c := range []struct {
		old, scope string
		want       bool
	}{
		{topicOwnerOnly, "assistant", true},
		{topicOwnerOnly, topicProjectAgent, true},
		{topicOwnerOnly, topicNotToHandle, true},
		{topicNotToHandle, topicOwnerOnly, true},
		{topicNotToHandle, "assistant", true},
		{topicOwnerOnly, topicOwnerOnly, false},
		{topicNotToHandle, topicNotToHandle, false},
		{"assistant", topicOwnerOnly, false},
		{"assistant", topicNotToHandle, false},
		{topicProjectAgent, "assistant", false},
	} {
		if got := TopicScopeChangeRequiresApproval(c.old, c.scope); got != c.want {
			t.Errorf("%s -> %s: got %v, want %v", c.old, c.scope, got, c.want)
		}
	}
}

func TestMessageTopicChangeRequiresApproval(t *testing.T) {
	for _, c := range []struct {
		scope, source string
		old, topic    int64
		want          bool
	}{
		{topicOwnerOnly, topicSourceExplicit, 2, 1, true},
		{topicOwnerOnly, topicSourceExplicit, 2, 0, true},
		{topicNotToHandle, topicSourceExplicit, 2, 3, true},
		{topicOwnerOnly, topicSourceExplicit, 2, 2, false},
		{topicOwnerOnly, "herite", 2, 1, false},
		{topicOwnerOnly, "", 2, 1, false},
		{"assistant", topicSourceExplicit, 1, 2, false},
		{topicProjectAgent, topicSourceExplicit, 1, 0, false},
	} {
		if got := MessageTopicChangeRequiresApproval(c.scope, c.source, c.old, c.topic); got != c.want {
			t.Errorf("%s/%q %d -> %d: got %v, want %v", c.scope, c.source, c.old, c.topic, got, c.want)
		}
	}
}

func alertCodesOf(alerts []PreflightAlert) []string {
	codes := []string{}
	for _, alert := range alerts {
		codes = append(codes, alert.Code)
	}
	return codes
}

func TestReserveAlertsBlockOnAnyReservedTopic(t *testing.T) {
	tr := mustTranslator(t, "en")
	declared := PreflightTopic{Label: "Dashboard", Perimeter: "assistant"}
	held := PreflightTopic{Label: "Budget", Perimeter: topicOwnerOnly}
	if got := WithReserveAlerts(nil, []PreflightTopic{declared}, tr); len(got) != 0 {
		t.Errorf("a free topic raises %v", got)
	}
	got := WithReserveAlerts(nil, []PreflightTopic{declared, held}, tr)
	if !slices.Equal(alertCodesOf(got), []string{alertCodeSujetTitulaireSeul}) || !got[0].Blocks() {
		t.Errorf("alerts: %v", got)
	}
	if again := WithReserveAlerts(got, []PreflightTopic{held}, tr); len(again) != 1 {
		t.Errorf("the same alert is told twice: %v", again)
	}
	refused := EvaluatePreflightConfirmation(PreflightConfirmation{State: PreflightStateOpen,
		ExpiresAt: "2026-12-31T10:20:00Z", Now: "2026-12-31T10:00:00Z", Commitment: CommitmentNo, Alerts: got}, tr)
	if len(refused) != 1 || refused[0].Code != codeBlockingAlertSubcoded+":"+alertCodeSujetTitulaireSeul {
		t.Errorf("refusals: %v", refused)
	}
}

func TestPreflightUseRefusesAReservedTopic(t *testing.T) {
	tr := mustTranslator(t, "en")
	use := PreflightUse{Reserved: []PreflightTopic{{Perimeter: topicNotToHandle}}}
	want := codeBlockingAlertSubcoded + ":" + alertCodeSujetNePasTraiter
	if !slices.ContainsFunc(EvaluatePreflightUse(&SealedPreflight{}, use, tr),
		func(r Refusal) bool { return r.Code == want }) {
		t.Errorf("no refusal %s", want)
	}
}
