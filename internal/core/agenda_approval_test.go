package core

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRecordedYesCoversItsTextOnly(t *testing.T) {
	yes := RecordedYes{ApprovalID: 4, Seal: "abc", At: "2026-10-16T09:00:00Z"}
	context := WithRecordedYes(NewOrderedObject(Field{Key: "alertes", Value: ListValue(nil)}), yes)
	stored, err := PythonJSON(ObjectValue(context))
	if err != nil {
		t.Fatal(err)
	}
	read, _, ok := ParseConfirmContext(stored)
	got, found := RecordedYesOf(read)
	if !ok || !found || got != yes {
		t.Fatalf("stored yes = %+v %v %v from %s", got, found, ok, stored)
	}
	for _, c := range []struct {
		name string
		yes  RecordedYes
		seal string
		want bool
	}{
		{"the text of the yes", yes, "abc", true},
		{"another text", yes, "abd", false},
		{"no text", yes, "", false},
		{"no yes", RecordedYes{}, "", false},
		{"no approval behind it", RecordedYes{Seal: "abc"}, "abc", false},
	} {
		if c.yes.Covers(c.seal) != c.want {
			t.Errorf("%s: covers = %v", c.name, !c.want)
		}
	}
	if _, found := RecordedYesOf(WithoutStaleYes(context, "abd")); found {
		t.Error("another confirmed text must drop the yes")
	}
	if _, found := RecordedYesOf(WithoutStaleYes(context, "abc")); !found {
		t.Error("the same confirmed text keeps the yes")
	}
	if _, found := WithoutStaleYes(context, "abd").Get("alertes"); !found {
		t.Error("dropping the yes keeps the rest of the context")
	}
}

func TestCalendarApprovalSource(t *testing.T) {
	for _, c := range []struct {
		name                      string
		send                      string
		suspended, covers, option bool
		want                      CalendarApprovalFrom
		ignored                   bool
	}{
		{"proposal, the option alone", SendProposal, false, false, true, CalendarNoApproval, false},
		{"proposal, nothing", SendProposal, false, false, false, CalendarNoApproval, false},
		{"proposal, recorded", SendProposal, false, true, false, CalendarApprovalRecorded, false},
		{"proposal, recorded and the option", SendProposal, false, true, true, CalendarApprovalRecorded, true},
		{"auto, the option", SendAuto, false, false, true, CalendarApprovalOption, false},
		{"auto, nothing", SendAuto, false, false, false, CalendarNoApproval, false},
		{"auto suspended, the option", SendAuto, true, false, true, CalendarNoApproval, false},
		{"auto suspended, recorded", SendAuto, true, true, false, CalendarApprovalRecorded, false},
		{"never, the option", SendNever, false, false, true, CalendarNoApproval, false},
		{"unknown mode, the option", "", false, false, true, CalendarNoApproval, false},
	} {
		got, ignored := CalendarApprovalSource(c.send, c.suspended, c.covers, c.option)
		if got != c.want || ignored != c.ignored {
			t.Errorf("%s: %v ignored %v", c.name, got, ignored)
		}
	}
}

func TestNeverWinsOverARecordedYes(t *testing.T) {
	req := ActionRequest{Mode: SendMode{Send: SendNever}, Now: guardNow, VerifyMode: ApprovalVerifyNone,
		Approval: ApprovalEvidence{Present: true, Source: ApprovalSourceDeclared}}
	got := refusalCodes(EvaluateCalendarWrite(req, mustTranslator(t, "en")))
	if !reflect.DeepEqual(got, []string{CodeModeNever}) {
		t.Errorf("refusals %q", got)
	}
}

func TestMissingYesNamesThePreflight(t *testing.T) {
	req := ActionRequest{Mode: SendMode{Send: SendProposal}, Now: guardNow, PreflightRef: "PF-12"}
	got := EvaluateCalendarWrite(req, mustTranslator(t, "en"))
	if len(got) != 1 || got[0].Code != CodeApprovalMissing || got[0].Fix == nil ||
		!strings.Contains(got[0].Reason, "preflight approve PF-12") || !strings.Contains(*got[0].Fix, "--preflight PF-12") {
		t.Errorf("refusals %+v", got)
	}
}

func TestCheckOwnerYesTarget(t *testing.T) {
	const now, later = "2026-10-16T09:00:00Z", "2026-10-16T09:20:00Z"
	send := int64(3)
	yes := RecordedYes{ApprovalID: 4, Seal: "abc", At: now}
	for _, c := range []struct {
		name     string
		change   func(*YesTarget)
		recorded RecordedYes
		standing bool
		want     []string
	}{
		{"confirmed", nil, RecordedYes{}, false, nil},
		{"reaction", func(y *YesTarget) { y.Action = PreflightActionReaction }, RecordedYes{}, false,
			[]string{CodePreflightActionDifferent}},
		{"message", func(y *YesTarget) { y.Action = PreflightActionMessage }, RecordedYes{}, false,
			[]string{CodePreflightActionDifferent}},
		{"not confirmed", func(y *YesTarget) { y.State = PreflightStateOpen }, RecordedYes{}, false,
			[]string{CodePreflightNotConfirmed}},
		{"expired", func(y *YesTarget) { y.Now = later }, RecordedYes{}, false, []string{CodePreflightExpired}},
		{"used", func(y *YesTarget) { y.State, y.SendID = PreflightStateConsumed, &send }, yes, true,
			[]string{CodePreflightAlreadyUsed}},
		{"cancelled", func(y *YesTarget) { y.State = PreflightStateCancelled }, RecordedYes{}, false,
			[]string{CodePreflightNotConfirmed}},
		{"second yes on the same text", nil, yes, true, []string{"app error"}},
		{"the first yes was erased", nil, yes, false, nil},
		{"the text changed since", func(y *YesTarget) { y.TextSeal = "abd" }, yes, true, nil},
	} {
		target := YesTarget{Reference: "PF-1", Action: PreflightActionAgenda, State: PreflightStateConfirmed,
			ExpiresAt: later, TextSeal: "abc", Now: now}
		if c.change != nil {
			c.change(&target)
		}
		err := CheckOwnerYesTarget(target, c.recorded, c.standing, mustTranslator(t, "en"))
		var got []string
		var refused *RefusalsError
		var failed *AppError
		switch {
		case errors.As(err, &refused):
			got = refusalCodes(refused.Refusals)
		case errors.As(err, &failed):
			got = []string{"app error"}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q (%v)", c.name, got, c.want, err)
		}
	}
}

func TestOwnerYesApprovalRefusals(t *testing.T) {
	const confirmed = "2026-10-16T09:00:00Z"
	at := func(s string) *string { return &s }
	for _, c := range []struct {
		name     string
		approval ApprovalRow
		want     []string
	}{
		{"declared", ApprovalRow{Source: ApprovalSourceDeclared}, []string{}},
		{"notes, after", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: at("2026-10-16T09:01:00Z")}, []string{}},
		{"notes, before", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: at("2026-10-16T08:59:00Z")},
			[]string{CodeApprovalPredates}},
		{"notes, the same second", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: at(confirmed)},
			[]string{CodeApprovalPredates}},
		{"no instant", ApprovalRow{Source: ApprovalSourceNotes}, []string{CodeApprovalPredates}},
		{"owner's thread", ApprovalRow{Source: ApprovalSourceBridge, Thread: 10, SaidAt: at("2026-10-16T09:01:00Z")}, []string{}},
		{"another thread", ApprovalRow{Source: ApprovalSourceBridge, Thread: 11, SaidAt: at("2026-10-16T09:01:00Z")},
			[]string{CodeApprovalOutsideThread}},
	} {
		got := refusalCodes(OwnerYesApprovalRefusals(c.approval, "10", confirmed, mustTranslator(t, "en")))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCalendarSummaryTellsWhatIsSealed(t *testing.T) {
	tr := mustTranslator(t, "en")
	loc := time.FixedZone("Local", 3600)
	start, end, subject, place, body := "2026-10-20T08:00:00Z", "2026-10-20T09:00:00Z", "Review", "Room 2", "Agenda attached"
	meeting := CalendarWrite{Operation: CalendarMeeting, Fields: CalendarFields{Subject: &subject, Start: &start, End: &end,
		Location: &place, Body: &body, Invitees: []CalendarInvitee{
			{Address: "bo@example.com", Role: InviteeOptional}, {Address: "al@example.com", Role: InviteeRequired}}}}
	got := CalendarSummary(meeting, nil, map[string]string{"al@example.com": "Al"}, loc, tr)
	want := []string{
		"Create a meeting and invite people",
		"Title: Review",
		"Date and time: 2026-10-20 09:00 (UTC+01:00) to 10:00",
		"Invited: Al <al@example.com>",
		"Invited (optional): bo@example.com",
		"Location: Room 2",
		"Text: Agenda attached",
	}
	if !slices.Equal(got, want) {
		t.Errorf("meeting:\n got %q\nwant %q", got, want)
	}
	title := "Weekly"
	event := &CalendarSummaryEvent{Subject: &title, Start: start, End: end}
	for _, c := range []struct {
		write CalendarWrite
		want  []string
	}{
		{CalendarWrite{Operation: CalendarReply, EventRef: "ev-1", Answer: CalendarAnswerDecline, Comment: "Sorry"},
			[]string{"Decline an invitation", "Event: Weekly", "Currently: 2026-10-20 09:00 (UTC+01:00) to 10:00",
				"Text sent with the answer: Sorry", "The answer is not sent to the organizer"}},
		{CalendarWrite{Operation: CalendarDelete, EventRef: "ev-1"},
			[]string{"Delete an event", "Event: Weekly", "Currently: 2026-10-20 09:00 (UTC+01:00) to 10:00"}},
		{CalendarWrite{Operation: CalendarModify, EventRef: "ev-1", Fields: CalendarFields{Start: &end}},
			[]string{"Change an event (only what is listed below changes)", "Event: Weekly",
				"Currently: 2026-10-20 09:00 (UTC+01:00) to 10:00", "Starts: 2026-10-20 10:00 (UTC+01:00)"}},
		{CalendarWrite{Operation: CalendarCreate, Fields: CalendarFields{Subject: &subject}},
			[]string{"Create an event", "Title: Review"}},
	} {
		if got := CalendarSummary(c.write, event, nil, loc, tr); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.write.Operation, got, c.want)
		}
	}
}

func TestConfirmedCalendarNext(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name      string
		send      string
		suspended bool
		asksYes   bool
	}{
		{"proposal", SendProposal, false, true},
		{"auto", SendAuto, false, false},
		{"auto suspended", SendAuto, true, true},
	} {
		got := ConfirmedCalendarNext(c.send, c.suspended, "PF-7", tr)
		if strings.Contains(got, "preflight approve PF-7") != c.asksYes {
			t.Errorf("%s: next = %q", c.name, got)
		}
		if !strings.Contains(got, "agenda") && !c.asksYes || strings.Contains(got, " send ") {
			t.Errorf("%s: next names no calendar write: %q", c.name, got)
		}
	}
}
