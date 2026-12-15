// Pure unit tests of cases in triage (ported from the `dossiers` cases of the Python suite):
// the burst, the closure cascade, the coded reason, the waiting-owner deadline, due cases,
// working days between instants, and the cases section of `to-handle`.
package core

import (
	"testing"
	"time"
)

func caseMsg(id int64, received, status, sender string, known, fromOwner bool, caseID int64, caseKnown bool) CaseMessage {
	return CaseMessage{ID: id, Received: received, Status: status, Sender: sender, Known: known,
		FromOwner: fromOwner, CaseID: caseID, CaseKnown: caseKnown}
}

func TestBurstCaseMessageIDsAttachesTheOpenBurst(t *testing.T) {
	messages := []CaseMessage{
		caseMsg(3, "2026-10-16T10:00:00Z", "a_lire", "autrui", true, false, 0, false),
		caseMsg(1, "2026-10-16T09:00:00Z", "nouveau", "autrui", true, false, 0, false),
		caseMsg(2, "2026-10-16T09:30:00Z", "a_repondre", "titulaire", true, true, 0, false), // a reply
		caseMsg(4, "2026-10-16T11:00:00Z", "clos", "autrui", true, false, 0, false),         // closed
		caseMsg(5, "2026-10-16T12:00:00Z", "a_lire", "autrui", true, false, 7, true),        // in an active case
		caseMsg(6, "2026-10-16T12:30:00Z", "a_lire", "", false, true, 0, false),             // owner reply by fallback
		caseMsg(7, "2026-10-16T13:00:00Z", "a_lire", "", false, false, 9, true),             // in a closed case: free
	}
	// opened from the closed message 4: the anchor itself always joins, oldest first
	got := BurstCaseMessageIDs(messages, 4, map[int64]bool{7: true})
	want := []int64{1, 3, 4, 7}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestClosedCaseMessageIDsKeepsOnlyOpen(t *testing.T) {
	messages := []CaseMessage{
		caseMsg(2, "2026-10-16T10:00:00Z", "propose", "autrui", true, false, 0, false),
		caseMsg(1, "2026-10-16T09:00:00Z", "nouveau", "autrui", true, false, 0, false),
		caseMsg(3, "2026-10-16T11:00:00Z", "envoye", "autrui", true, false, 0, false),
	}
	got := ClosedCaseMessageIDs(messages)
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestCaseClosedReasonRoundTrip(t *testing.T) {
	if got := CaseClosedReason(42); got != "case_closed #42" {
		t.Fatalf("got %q", got)
	}
	if id, ok := CaseIDFromClosedReason("case_closed #42 extra"); !ok || id != 42 {
		t.Fatalf("read back: %d %v", id, ok)
	}
	if id, ok := CaseIDFromClosedReason("  case_closed #7"); !ok || id != 7 {
		t.Fatalf("trimmed: %d %v", id, ok)
	}
	for _, reason := range []string{"", "closed by the owner", "case_closed #x", "xcase_closed #3", "case_closed#3"} {
		if _, ok := CaseIDFromClosedReason(reason); ok {
			t.Errorf("%q names no case", reason)
		}
	}
}

func TestWaitingOwnerDeadlineCountsWorkingDays(t *testing.T) {
	loc, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("zone: %v", err)
	}
	// Friday 2026-10-16, +1 working day is Monday 2026-10-19, same wall time
	got, err := WaitingOwnerDeadline("2026-10-16T09:00:00Z", 1, loc)
	if err != nil {
		t.Fatalf("deadline: %v", err)
	}
	if got != "2026-10-19T09:00:00Z" {
		t.Fatalf("got %q", got)
	}
	if got, err := WaitingOwnerDeadline("2026-10-16T09:00:00Z", DefaultWaitingOwnerDays, loc); err != nil || got == "" {
		t.Fatalf("the default five working days: %q %v", got, err)
	}
	if _, err := WaitingOwnerDeadline("not-a-date", 5, loc); err == nil {
		t.Fatal("a bad instant is refused")
	}
}

func TestCaseDueAndDueWaitingOwner(t *testing.T) {
	now := "2026-10-20T09:00:00Z"
	cases := []CaseRow{
		{ID: 1, State: CaseStateWaitingOwner, Deadline: "2026-10-19T09:00:00Z"},
		{ID: 2, State: CaseStateWaitingOwner, Deadline: "2026-10-21T09:00:00Z"},
		{ID: 3, State: CaseStateOpen, Deadline: "2026-10-19T09:00:00Z"},
		{ID: 4, State: CaseStateWaitingOwner},
		{ID: 5, State: CaseStateClosed, Deadline: "2026-10-19T09:00:00Z"},
		{ID: 6, State: CaseStateWaitingOwner, Deadline: "garbage"},
	}
	if !CasePastDeadline(cases[0], now) || CasePastDeadline(cases[1], now) || !CasePastDeadline(cases[2], now) {
		t.Fatal("due is active and past its deadline")
	}
	due := DueWaitingOwnerCases(cases, now)
	if len(due) != 1 || due[0].ID != 1 {
		t.Fatalf("only the waiting-owner case past due: %v", due)
	}
}

func TestWorkingDaysBetween(t *testing.T) {
	utc := time.UTC
	// Friday to Monday: one working day passes
	if n, err := WorkingDaysBetween("2026-10-16T09:00:00Z", "2026-10-19T09:00:00Z", utc); err != nil || n != 1 {
		t.Fatalf("fri to mon: %d %v", n, err)
	}
	if n, _ := WorkingDaysBetween("2026-10-19T09:00:00Z", "2026-10-16T09:00:00Z", utc); n != -1 {
		t.Fatalf("reversed is negative: %d", n)
	}
	if n, _ := WorkingDaysBetween("2026-10-16T09:00:00Z", "2026-10-16T18:00:00Z", utc); n != 0 {
		t.Fatalf("the same day is zero: %d", n)
	}
	// a full week
	if n, _ := WorkingDaysBetween("2026-10-12T09:00:00Z", "2026-10-19T09:00:00Z", utc); n != 5 {
		t.Fatalf("mon to mon over a week: %d", n)
	}
	if _, err := WorkingDaysBetween("x", "2026-10-19T09:00:00Z", utc); err == nil {
		t.Fatal("a bad start is refused")
	}
}

func TestCaseSectionReasonsAndOrder(t *testing.T) {
	loc := time.UTC
	now := "2026-10-20T09:00:00Z" // a Tuesday
	cases := []CaseRow{
		{ID: 2, Title: "second", State: CaseStateWaitingOwner, Deadline: "2026-10-21T09:00:00Z"},
		{ID: 1, Title: "first", State: CaseStateWaitingOwner, Deadline: "2026-10-19T09:00:00Z"},
		{ID: 3, Title: "quiet", State: CaseStateOpen},
		{ID: 4, Title: "busy", State: CaseStateOpen},
		{ID: 5, Title: "done", State: CaseStateClosed, Deadline: "2026-10-19T09:00:00Z"},
		{ID: 6, Title: "open due", State: CaseStateWaitingThirdParty, Deadline: "2026-10-18T09:00:00Z"},
	}
	section, err := CaseSection(cases, map[int64]int{4: 3}, now, loc)
	if err != nil {
		t.Fatalf("section: %v", err)
	}
	// deadline first (earliest first), the one without a deadline last
	wantIDs := []int64{6, 1, 2, 4}
	if len(section) != len(wantIDs) {
		t.Fatalf("got %v", section)
	}
	for i, id := range wantIDs {
		if section[i].CaseID != id {
			t.Fatalf("entry %d: got %d want %d (%v)", i, section[i].CaseID, id, section)
		}
	}
	if got := section[0].Reasons; len(got) != 1 || got[0] != "due" {
		t.Fatalf("a third-party case past deadline is only due: %v", got)
	}
	if got := section[1].Reasons; len(got) != 2 || got[0] != "waiting_owner" || got[1] != "due" {
		t.Fatalf("waiting owner and due: %v", got)
	}
	if section[1].WorkingDays == nil || *section[1].WorkingDays != -1 {
		t.Fatalf("one working day overdue: %v", section[1].WorkingDays)
	}
	if got := section[3].Reasons; len(got) != 1 || got[0] != "new_messages" || section[3].NewMessages != 3 {
		t.Fatalf("new messages: %v", got)
	}
	if section[3].Deadline != nil || section[3].WorkingDays != nil {
		t.Fatal("no deadline, no working days")
	}
}
