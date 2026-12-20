package core

import "testing"

func TestCheckFollowUpRefusals(t *testing.T) {
	cleared := QualifyClearedRetry
	cases := []struct {
		name    string
		status  string
		retry   *string
		todo    string
		already bool
		want    string
	}{
		{"todo with a cleared date", "a_repondre", &cleared, "call", false, QualifyNeedsDateKey},
		{"date on a settled message without todo", "clos", strPtr("2026-12-31"), "", false, QualifyNeedsTodoKey},
		{"date on a sent message without todo", "envoye", strPtr("2026-12-31"), "", false, QualifyNeedsTodoKey},
		{"a follow-up already stands: the date moves alone", "clos", strPtr("2026-12-31"), "", true, ""},
		{"date on an open message", "a_repondre", strPtr("2026-12-31"), "", false, ""},
		{"cleared date without todo", "clos", &cleared, "", false, ""},
		{"nothing", "clos", nil, "", false, ""},
	}
	for _, tc := range cases {
		if got := CheckFollowUp(tc.status, tc.retry, tc.todo, tc.already); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestDefaultRetryApplies(t *testing.T) {
	date := strPtr("2026-12-31")
	if !DefaultRetryApplies("call", nil, false) {
		t.Error("a todo with no date and no standing date must get the default day")
	}
	if DefaultRetryApplies("", nil, false) || DefaultRetryApplies("call", date, false) || DefaultRetryApplies("call", nil, true) {
		t.Error("no todo, a given date or a standing date must not get the default day")
	}
}

func TestNoReplyReasonText(t *testing.T) {
	if got := NoReplyReasonText(nil); got != NoReplyReason {
		t.Errorf("no detail: %q", got)
	}
	if got := NoReplyReasonText(strPtr("  \t ")); got != NoReplyReason {
		t.Errorf("blank detail: %q", got)
	}
	if got := NoReplyReasonText(strPtr("  just an FYI ")); got != "no_reply_needed: just an FYI" {
		t.Errorf("detail: %q", got)
	}
}

func TestQualifyHasContent(t *testing.T) {
	if QualifyHasContent(false, false, false) {
		t.Error("nothing given must not qualify")
	}
	if !QualifyHasContent(true) || !QualifyHasContent(false, false, true) {
		t.Error("no-reply or one given option must qualify")
	}
}
