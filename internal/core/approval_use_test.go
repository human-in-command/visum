package core

import (
	"strings"
	"testing"
)

func TestApprovalUseRefusalsOfAVerifiedApproval(t *testing.T) {
	tr := approvalTestTranslator(t)
	now := "2026-10-20T10:00:00Z"
	cases := []struct {
		name  string
		row   ApprovalRow
		used  bool
		codes []string
	}{
		{"notes said an hour ago", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: strRef("2026-10-20T09:00:00Z")}, false,
			[]string{}},
		{"bridge said exactly at the window's edge", ApprovalRow{Source: ApprovalSourceBridge, Thread: 42,
			SaidAt: strRef("2026-10-19T10:00:00Z")}, false, []string{}},
		{"notes said twenty days ago", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: strRef("2026-09-30T10:00:00Z")},
			false, []string{CodeApprovalPredates}},
		{"bridge said one second past the window", ApprovalRow{Source: ApprovalSourceBridge, Thread: 42,
			SaidAt: strRef("2026-10-19T09:59:59Z")}, false, []string{CodeApprovalPredates}},
		{"no instant proves nothing", ApprovalRow{Source: ApprovalSourceNotes}, false, []string{CodeApprovalPredates}},
		{"an unreadable instant proves nothing", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: strRef("yesterday")},
			false, []string{CodeApprovalPredates}},
		{"fresh but already used", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: strRef("2026-10-20T09:59:00Z")}, true,
			[]string{CodeApprovalAlreadyUsed}},
		{"old and already used", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: strRef("2026-09-30T10:00:00Z")}, true,
			[]string{CodeApprovalPredates, CodeApprovalAlreadyUsed}},
	}
	for _, c := range cases {
		got := decisionCodes(ApprovalUseRefusals(c.row, c.used, now, tr))
		if strings.Join(got, ",") != strings.Join(c.codes, ",") {
			t.Errorf("%s: want %v, got %v", c.name, c.codes, got)
		}
	}
}

func TestApprovalUseRefusalsLeaveADeclaredApprovalAlone(t *testing.T) {
	tr := approvalTestTranslator(t)
	declared := ApprovalRow{Source: ApprovalSourceDeclared, Thread: ApprovalThreadDeclared}
	if got := ApprovalUseRefusals(declared, true, "2026-10-20T10:00:00Z", tr); len(got) != 0 {
		t.Fatalf("under verify = none nothing changes: %v", got)
	}
}

func TestApprovalUseRefusalsSayTheReasonAndTheWindow(t *testing.T) {
	tr := approvalTestTranslator(t)
	row := ApprovalRow{Source: ApprovalSourceNotes, SaidAt: strRef("2026-09-30T10:00:00Z")}
	got := ApprovalUseRefusals(row, true, "2026-10-20T10:00:00Z", tr)
	if len(got) != 2 {
		t.Fatalf("want two refusals, got %v", got)
	}
	if !strings.Contains(got[0].Reason, "2026-09-30T10:00:00Z") || !strings.Contains(got[0].Reason, "24") {
		t.Errorf("the stale refusal names when the approval was said and the window: %q", got[0].Reason)
	}
	if got[1].Reason == "" || strings.HasPrefix(got[1].Reason, "refus.") {
		t.Errorf("the reuse refusal has a translated reason: %q", got[1].Reason)
	}
}
