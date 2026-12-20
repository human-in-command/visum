package core

import (
	"strings"
	"testing"
	"time"
)

func TestParseAgendaTimeAndDayWindowTranslated(t *testing.T) {
	tr := mustTranslator(t, "en")
	utc := time.UTC
	got, err := ParseAgendaTimeTranslated("2026-10-20 14:30", utc, tr)
	if err != nil || got != "2026-10-20T14:30:00Z" {
		t.Fatalf("ParseAgendaTimeTranslated = %q, %v", got, err)
	}
	if _, err := ParseAgendaTimeTranslated("not-a-time", utc, tr); err == nil || !strings.Contains(err.Error(), "unreadable time") {
		t.Fatalf("expected translated unreadable time error, got %v", err)
	}
	s, e, err := DayWindowTranslated("2026-10-20..2026-10-22", utc, 366, tr)
	if err != nil || s != "2026-10-20T00:00:00Z" || e != "2026-10-23T00:00:00Z" {
		t.Fatalf("DayWindowTranslated = %q..%q, %v", s, e, err)
	}
	for _, tc := range []struct {
		name string
		day  string
		want string
	}{
		{"unreadable", "tomorrow", "unreadable day"},
		{"nonexistent", "2026-02-30", "date does not exist"},
		{"reversed", "2026-10-22..2026-10-20", "precedes the first"},
		{"too_long", "2026-01-01..2027-06-01", "days at most"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := DayWindowTranslated(tc.day, utc, 366, tr); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("DayWindowTranslated(%q) error = %v, want substring %q", tc.day, err, tc.want)
			}
		})
	}
}

func TestAgendaModifyTimeFlags(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"", CommitmentYes},
		{"subject,location", CommitmentNo},
		{"subject,start", CommitmentYes},
		{"shown-as", CommitmentYes},
		{"day", CommitmentYes},
	} {
		flags := AgendaModifyTimeFlags(tc.raw)
		comm := CalendarCommitmentOf(CalendarWrite{Operation: CalendarModify, Fields: flags}, nil, nil, tr)
		if comm.Required != tc.want {
			t.Fatalf("fields=%q -> commitment=%q, want %q", tc.raw, comm.Required, tc.want)
		}
	}
}

func TestAgendaActionConflicts(t *testing.T) {
	loc := time.UTC
	busy := "busy"
	e1 := AgendaEvent{ID: 1, StartISO: "2026-10-20T10:00:00Z", EndISO: "2026-10-20T11:00:00Z", ShownAs: &busy}
	e2 := AgendaEvent{ID: 2, StartISO: "2026-10-20T10:30:00Z", EndISO: "2026-10-20T11:30:00Z", ShownAs: &busy}
	e3 := AgendaEvent{ID: 3, StartISO: "2026-10-20T14:00:00Z", EndISO: "2026-10-20T15:00:00Z", ShownAs: &busy}
	all := []AgendaEvent{e1, e2, e3}

	committed, lifted, err := AgendaActionConflicts(CalendarReply, CalendarAnswerAccept, &e1, CalendarFields{}, all, nil, loc)
	if err != nil || len(committed) != 1 || committed[0].Event.ID != 2 || len(lifted) != 0 {
		t.Fatalf("accept conflicts = %+v / %+v, err=%v", committed, lifted, err)
	}
	committed, lifted, err = AgendaActionConflicts(CalendarReply, CalendarAnswerDecline, &e1, CalendarFields{}, all, nil, loc)
	if err != nil || len(committed) != 0 || len(lifted) != 1 || lifted[0].Event.ID != 2 {
		t.Fatalf("decline conflicts = %+v / %+v, err=%v", committed, lifted, err)
	}
	// Linked pair (1, 2) must not count as a conflict.
	committed, _, err = AgendaActionConflicts(CalendarReply, CalendarAnswerAccept, &e1, CalendarFields{}, all, [][2]int64{{1, 2}}, loc)
	if err != nil || len(committed) != 0 {
		t.Fatalf("linked pair should be excluded, got %+v, %v", committed, err)
	}
	// Move e1 to overlap e3: e2 is lifted, e3 is committed.
	newStart, newEnd := "2026-10-20T14:15:00Z", "2026-10-20T15:15:00Z"
	committed, lifted, err = AgendaActionConflicts(CalendarModify, "", &e1, CalendarFields{Start: &newStart, End: &newEnd}, all, nil, loc)
	if err != nil || len(committed) != 1 || committed[0].Event.ID != 3 || len(lifted) != 1 || lifted[0].Event.ID != 2 {
		t.Fatalf("modify conflicts = %+v / %+v, err=%v", committed, lifted, err)
	}
	// Create overlapping e3 commits conflict on virtual event.
	committed, lifted, err = AgendaActionConflicts(CalendarCreate, "", nil, CalendarFields{Start: &newStart, End: &newEnd}, all, nil, loc)
	if err != nil || len(committed) != 1 || committed[0].Event.ID != 3 || len(lifted) != 0 {
		t.Fatalf("create conflicts = %+v / %+v, err=%v", committed, lifted, err)
	}
}

func TestAgendaModePIDsAndDefaultRecipients(t *testing.T) {
	p2, p5 := int64(2), int64(5)
	attendees := []AgendaAttendee{
		{Name: "Daniel", PersonID: &p2, Role: "organisateur"}, //nolint:misspell // stored role name
		{Name: "Alex", PersonID: &p5, Role: "requis", IsOwner: true},
	}
	if pids := AgendaModePIDs(attendees); len(pids) != 1 || pids[0] != 2 {
		t.Fatalf("AgendaModePIDs = %v, want [2]", pids)
	}
	if recips := AgendaDefaultRecipients(attendees, []int64{5}); len(recips) != 1 || recips[0] != "2" {
		t.Fatalf("AgendaDefaultRecipients = %v, want [2]", recips)
	}
	// When only the owner is present, mode PIDs are empty and default recipient falls back to first owner ID.
	ownerOnly := []AgendaAttendee{{Name: "Alex", PersonID: &p5, Role: "organisateur", IsOwner: true}} //nolint:misspell // stored role name
	if pids := AgendaModePIDs(ownerOnly); len(pids) != 0 {
		t.Fatalf("owner organizer mode PIDs = %v, want empty", pids)
	}
	if recips := AgendaDefaultRecipients(ownerOnly, []int64{5}); len(recips) != 1 || recips[0] != "5" {
		t.Fatalf("owner fallback recipients = %v, want [5]", recips)
	}
}

func TestFilterDefaultAgendaTopicAlerts(t *testing.T) {
	tr := mustTranslator(t, "en")
	topicText := "agenda : repondre"                                           //nolint:misspell // internal default topic text
	qDrop := tr.T("preflight.demander_sujet", StringParam("sujet", topicText)) //nolint:misspell // catalogue key
	alerts := []PreflightAlert{
		{Code: "sujet_a_cadrer", Severity: AlertAttention, Text: "frame"}, //nolint:misspell // alert code
		{Code: "engagement", Severity: AlertAttention, Text: "commits"},
	}
	gotA, gotQ := FilterDefaultAgendaTopicAlerts(alerts, []string{qDrop, "Keep this question"}, topicText, tr)
	if len(gotA) != 1 || gotA[0].Code != "engagement" {
		t.Fatalf("filtered alerts = %+v", gotA)
	}
	if len(gotQ) != 1 || gotQ[0] != "Keep this question" {
		t.Fatalf("filtered questions = %+v", gotQ)
	}
}

func TestAgendaGuardrailsNegativeAndContextValue(t *testing.T) {
	tr := mustTranslator(t, "en")
	// Negative guardrail: declaring --commitment no on a committing meeting must be refused.
	comm := CalendarCommitmentOf(CalendarWrite{
		Operation: CalendarMeeting,
		Fields:    CalendarFields{Invitees: []CalendarInvitee{{Address: "daniel@client.example", Role: InviteeRequired}}},
	}, nil, nil, tr)
	refusals := CalendarOpeningRefusals(CommitmentNo, comm, tr)
	if len(refusals) != 1 || refusals[0].Code != CodeUndeclaredCommitment {
		t.Fatalf("expected engagement_sous_declare refusal, got %+v", refusals)
	}
	// Negative guardrail: committing calendar write with no rule defaults to SendNever.
	mode := CalendarModeFor(SendMode{Send: SendProposal}, CommitmentYes, CalendarMeeting, nil, tr)
	if mode.Send != SendNever {
		t.Fatalf("expected SendNever without rule, got %q", mode.Send)
	}
	// Context rendering for a meeting includes invites, reunion, hors_domaine and declare.
	start, end := "2026-10-20T14:00:00Z", "2026-10-20T15:00:00Z"
	teams := false
	inv := CalendarInvitee{Address: "daniel@client.example", Role: InviteeRequired}
	val := AgendaContextValue(AgendaOpenPrepared{
		Operation:      CalendarMeeting,
		Fields:         CalendarFields{Start: &start, End: &end, Teams: &teams},
		IsMeeting:      true,
		Invitees:       []CalendarInvitee{inv},
		InviteeDetails: map[string]MailRecipientDetail{"daniel@client.example": {Address: "daniel@client.example", Name: "Daniel Okafor"}},
		OwnerDomains:   []string{"larkspur.example"},
		Outside:        []CalendarInvitee{inv},
		Commitment:     comm,
	}, time.UTC, tr)
	raw, err := PythonJSON(val)
	if err != nil {
		t.Fatalf("PythonJSON: %v", err)
	}
	for _, want := range []string{`"operation": "reunion"`, `"invites": [`, `"reunion": {`, `"hors_domaine": ["daniel@client.example"]`, `"horaire_paris": "`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("AgendaContextValue JSON missing %s:\n%s", want, raw)
		}
	}
}
