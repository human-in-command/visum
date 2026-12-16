// Unit tests of the agenda conflict rules: what counts, what overlaps, linked pairs, decisions keys and
// the current decision, attendee labels.

package core

import (
	"testing"
)

func agendaEvent(id int64, start, end string) AgendaEvent {
	return AgendaEvent{ID: id, Ref: "ref", StartISO: start, EndISO: end}
}

func TestCountsForConflict(t *testing.T) {
	busy := agendaStrPtr("busy")
	free := agendaStrPtr("free")
	oof := agendaStrPtr("oof")
	declined := agendaStrPtr("declined")
	cases := []struct {
		name string
		ev   AgendaEvent
		want bool
	}{
		{"plain", agendaEvent(1, "2026-12-11T09:00:00Z", "2026-12-11T10:00:00Z"), true},
		{"cancelled", AgendaEvent{ID: 1, Cancelled: true}, false},
		{"declined", AgendaEvent{ID: 1, OwnerAnswer: declined}, false},
		{"shown free", AgendaEvent{ID: 1, ShownAs: free}, false},
		{"all-day default", AgendaEvent{ID: 1, AllDay: true}, false},
		{"all-day busy", AgendaEvent{ID: 1, AllDay: true, ShownAs: busy}, true},
		{"all-day away", AgendaEvent{ID: 1, AllDay: true, ShownAs: oof}, true},
	}
	for _, tc := range cases {
		if got := CountsForConflict(tc.ev); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestFindConflictsAndOverlaps(t *testing.T) {
	loc := parisZone(t)
	a := agendaEvent(1, "2026-12-11T09:00:00Z", "2026-12-11T10:30:00Z")
	b := agendaEvent(2, "2026-12-11T10:00:00Z", "2026-12-11T11:00:00Z")
	c := agendaEvent(3, "2026-12-11T11:00:00Z", "2026-12-11T12:00:00Z")
	conflicts, err := FindConflicts([]AgendaEvent{c, b, a}, nil, loc)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 1 || conflicts[0].Minutes != 30 || conflicts[0].A.ID != 1 || conflicts[0].B.ID != 2 {
		t.Fatalf("conflicts: %+v", conflicts)
	}
	linked, err := FindConflicts([]AgendaEvent{a, b}, [][2]int64{{1, 2}}, loc)
	if err != nil || len(linked) != 0 {
		t.Fatalf("a linked pair is no conflict: %+v (%v)", linked, err)
	}
	overlaps, err := OverlapsWith(a, []AgendaEvent{a, b, c}, nil, loc)
	if err != nil || len(overlaps) != 1 || overlaps[0].Event.ID != 2 || overlaps[0].Minutes != 30 {
		t.Fatalf("overlaps: %+v (%v)", overlaps, err)
	}
	minutes, err := OverlapMinutes(a, c, loc)
	if err != nil || minutes != 0 {
		t.Fatalf("touching events overlap 0: %v (%v)", minutes, err)
	}
	notResponded := agendaStrPtr("notResponded")
	inv := AgendaEvent{ID: 9, OwnerAnswer: notResponded}
	if !IsUnansweredInvitation(inv) {
		t.Fatal("notResponded, not organizer, not block: unanswered")
	}
	inv.IsOrganizer = true
	if IsUnansweredInvitation(inv) {
		t.Fatal("the organizer's own meeting is no invitation to answer")
	}
}

func TestAgendaDecisions(t *testing.T) {
	uid := agendaStrPtr("uid-1")
	ev := AgendaEvent{ID: 5, Ref: "evt-ref", ICalUID: uid}
	occ := CurrentAgendaDecision(ev, []AgendaDecision{
		{ID: 3, Key: "serie:uid-1", Decision: AgendaDecisionDeclining, ValidFrom: "2026-12-01T00:00:00Z"},
		{ID: 7, Key: "evt:evt-ref", Decision: AgendaDecisionAttending, Source: AgendaDecisionOwnerSource, ValidFrom: "2026-12-02T00:00:00Z"},
		{ID: 9, Key: "evt:evt-ref", Decision: AgendaDecisionTentative, Source: "assistant", ValidFrom: "2026-12-03T00:00:00Z", ValidTo: agendaStrPtr("2026-12-04T00:00:00Z")},
	})
	if occ == nil || occ.ID != 7 {
		t.Fatalf("occurrence first, standing only: %+v", occ)
	}
	if key, err := AgendaDecisionKey(ev, true); err != nil || key != "serie:uid-1" {
		t.Fatalf("series key: %q (%v)", key, err)
	}
	occType := agendaStrPtr("occurrence")
	ev.EventType = occType
	if key, err := AgendaDecisionKey(ev, false); err != nil || key != "evt:evt-ref" {
		t.Fatalf("occurrence key: %q (%v)", key, err)
	}
	if _, err := AgendaDecisionKey(AgendaEvent{Ref: "x"}, true); err == nil {
		t.Fatal("a series decision without ical_uid is refused")
	}
	if !DecisionWithoutOwner(occ) && occ.Decision != AgendaDecisionAttending {
		t.Fatal()
	}
	declining := &AgendaDecision{Decision: AgendaDecisionDeclining, Source: "assistant"}
	if !DecisionWithoutOwner(declining) || OwnerStatedDecision(declining) != nil {
		t.Fatal("an assistant note informs, it does not bind")
	}
	stated := &AgendaDecision{Decision: AgendaDecisionAttending, Source: AgendaDecisionOwnerSource}
	if OwnerStatedDecision(stated) != stated {
		t.Fatal("the owner's word binds")
	}
	category := "direction"
	labels := AttendeeLabels(&category, nil)
	if len(labels) != 1 || labels[0] != "direction" {
		t.Fatalf("labels: %v", labels)
	}
	people := []AgendaAttendee{
		{Name: "Boss", Labels: labels},
		{Name: "Owner", IsOwner: true, Labels: labels},
		{Name: "Peer"},
	}
	important := ImportantAttendeeLabels(people)
	if len(important) != 1 || important[0] != "Boss (direction)" {
		t.Fatalf("important: %v", important)
	}
	accepted := agendaStrPtr("accepted")
	propose, remark := AgendaBlockToProposeForRemoval(false, false, false, accepted, false)
	if !propose || remark == "" {
		t.Fatalf("accepted invitation: %v %q", propose, remark)
	}
	if propose, _ := AgendaBlockToProposeForRemoval(true, false, false, accepted, false); propose {
		t.Fatal("a removed block is not proposed")
	}
}
