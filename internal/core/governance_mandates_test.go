// Pure unit tests of mandates, approvals and phase: acceptance rules, effective expiry,
// review due dates, and the reporting of each phase.
package core

import (
	"testing"
	"time"
)

func TestApprovalAcceptedRules(t *testing.T) {
	verified := ApprovalEvidence{Present: true, CheckStatus: ApprovalStatusVerified, Source: "bridge"}
	declared := ApprovalEvidence{Present: true, CheckStatus: ApprovalStatusUnverified, Source: ApprovalSourceDeclared}
	if !ApprovalAccepted(verified, "notes") {
		t.Fatal("a verified approval counts in a verified mode")
	}
	if ApprovalAccepted(declared, "notes") {
		t.Fatal("a declared approval does not count when verification is on")
	}
	if ApprovalAccepted(declared, "") {
		t.Fatal("a declared approval does not count with no mode given")
	}
	if !ApprovalAccepted(declared, "none") {
		t.Fatal("a declared approval counts when verification is off")
	}
	if ApprovalAccepted(ApprovalEvidence{}, "none") {
		t.Fatal("no approval counts for nothing")
	}
	if !MandateApprovalAccepted(ApprovalStatusVerified, "bridge", "bridge") {
		t.Fatal("a mandate on a verified approval stands")
	}
}

func TestProposalValidatedRules(t *testing.T) {
	verified := ApprovalEvidence{Present: true, CheckStatus: ApprovalStatusVerified}
	answer := "valide_tel_quel" //nolint:misspell // stored answer shared with Python
	decided := ProposalDecision{Present: true, State: "decidee", Answer: &answer}
	if !ProposalValidated(decided, verified, "") {
		t.Fatal("a decided proposal on a verified approval stands")
	}
	refused := "refuse"
	gone := decided
	gone.Answer = &refused
	if ProposalValidated(gone, verified, "") {
		t.Fatal("a refused answer un-validates the proposal")
	}
	open := ProposalDecision{Present: true, State: "ouverte"}
	if ProposalValidated(open, verified, "") {
		t.Fatal("an open proposal is not validated")
	}
	if ProposalValidated(ProposalDecision{}, verified, "") {
		t.Fatal("an absent proposal is not validated")
	}
}

func TestMandateEffectiveExpiryAndReview(t *testing.T) {
	basis := MandateBasis{State: MandateStateActive, ExpiresAt: "2026-02-01T08:00:00Z",
		ActiveFrom: "2026-01-01T08:00:00Z", CreatedAt: "2025-12-01T08:00:00Z"}
	state, computed := EffectiveMandateState(basis, "2026-02-01T08:00:00Z")
	if state != MandateStateExpired || !computed {
		t.Fatalf("reached expiry reads expired, computed: %q %v", state, computed)
	}
	state, computed = EffectiveMandateState(basis, "2026-01-15T08:00:00Z")
	if state != MandateStateActive || computed {
		t.Fatalf("before the end date it stays active: %q %v", state, computed)
	}
	proposed := MandateBasis{State: MandateStateProposed, ExpiresAt: "2026-01-01T08:00:00Z"}
	if state, _ := EffectiveMandateState(proposed, "2026-02-01T08:00:00Z"); state != MandateStateProposed {
		t.Fatalf("expiry only moves an active mandate: %q", state)
	}
	if got := LastReviewAt([]string{"2026-01-03T08:00:00Z", "2026-01-20T08:00:00Z"}, basis); got != "2026-01-20T08:00:00Z" {
		t.Fatalf("the latest active journal entry: %q", got)
	}
	if got := LastReviewAt(nil, basis); got != basis.ActiveFrom {
		t.Fatalf("then the activation instant: %q", got)
	}
	if got := LastReviewAt(nil, MandateBasis{CreatedAt: "2025-12-01T08:00:00Z"}); got != "2025-12-01T08:00:00Z" {
		t.Fatalf("then the creation instant: %q", got)
	}
	now := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	if !MandateReviewDue("2026-01-20T08:00:00Z", now) {
		t.Fatal("forty days without review is due")
	}
	if MandateReviewDue("2026-02-20T08:00:00Z", now) {
		t.Fatal("nine days without review is not due")
	}
	if MandateReviewDue("not-a-date", now) {
		t.Fatal("an unreadable instant is never due")
	}
}

func TestPhaseReportsRules(t *testing.T) {
	cases := []struct {
		phase, supervision string
		want               PhaseReports
	}{
		{"adoption", "selon_phase", PhaseReports{AfterEach: true, Daily: true}},
		{"croisiere", "selon_phase", PhaseReports{Weekly: true}},
		{"unknown", "", PhaseReports{AfterEach: true, Daily: true}},
		{"croisiere", SupervisionAfterEach, PhaseReports{AfterEach: true}},
		{"adoption", SupervisionAtCheckpoint, PhaseReports{Daily: true}},
		{"adoption", SupervisionNone, PhaseReports{}},
	}
	for _, c := range cases {
		if got := PhaseReportsFor(c.phase, c.supervision); got != c.want {
			t.Errorf("phase %q supervision %q: got %+v want %+v", c.phase, c.supervision, got, c.want)
		}
	}
}

func TestApprovalAuthorLabelEnglish(t *testing.T) {
	if got := ApprovalAuthorLabel("titulaire"); got != "owner" { //nolint:misspell // stored label shared with Python
		t.Fatalf("the owner label: %q", got)
	}
	if got := ApprovalAuthorLabel("other"); got != "other" {
		t.Fatalf("an unknown label stands as written: %q", got)
	}
}
