package core

import (
	"reflect"
	"testing"
)

func TestAgendaDecisionLabelAllConstants(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{AgendaDecisionAttending, "The owner is attending"},
		{AgendaDecisionSkipNoReply, "The owner is not attending and will not reply"},
		{AgendaDecisionDeclining, "The owner declines"},
		{AgendaDecisionDelegating, "The owner delegates"},
		{AgendaDecisionToDecide, "to be decided by the owner"},
		{AgendaDecisionTentative, "tentative (maybe)"},
		{AgendaDecisionCalledOff, "CANCELLED or moved by the organizer"},
		{"custom_value", "custom_value"},
	}
	for _, tc := range cases {
		if got := AgendaDecisionLabel(tc.in); got != tc.want {
			t.Errorf("AgendaDecisionLabel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAgendaDecisionKeysAndKey(t *testing.T) {
	plain := AgendaEvent{Ref: "ev-1"}
	if got := AgendaDecisionKeys(plain); !reflect.DeepEqual(got, []string{"evt:ev-1"}) {
		t.Errorf("plain keys = %v", got)
	}
	if _, err := AgendaDecisionKey(plain, true); err == nil {
		t.Error("expected error for series decision without ical_uid")
	}
	if got, err := AgendaDecisionKey(plain, false); err != nil || got != "evt:ev-1" {
		t.Errorf("plain non-series key = %q, %v", got, err)
	}

	withUID := AgendaEvent{Ref: "ev-2", ICalUID: strPtr("uid-2")}
	if got := AgendaDecisionKeys(withUID); !reflect.DeepEqual(got, []string{"evt:ev-2", "serie:uid-2"}) {
		t.Errorf("uid keys = %v", got)
	}
	if got, err := AgendaDecisionKey(withUID, false); err != nil || got != "serie:uid-2" {
		t.Errorf("non-occurrence default key = %q, %v", got, err)
	}

	occ := AgendaEvent{Ref: "ev-3", ICalUID: strPtr("uid-3"), EventType: strPtr("occurrence")}
	if got, err := AgendaDecisionKey(occ, false); err != nil || got != "evt:ev-3" {
		t.Errorf("occurrence key = %q, %v", got, err)
	}
	if got, err := AgendaDecisionKey(occ, true); err != nil || got != "serie:uid-3" {
		t.Errorf("occurrence series key = %q, %v", got, err)
	}

	exc := AgendaEvent{Ref: "ev-4", ICalUID: strPtr("uid-4"), EventType: strPtr("exception")}
	if got, err := AgendaDecisionKey(exc, false); err != nil || got != "evt:ev-4" {
		t.Errorf("exception key = %q, %v", got, err)
	}
}

func TestCurrentDecisionWithoutOwnerAndOwnerStated(t *testing.T) {
	ev := AgendaEvent{Ref: "ev-5", ICalUID: strPtr("uid-5")}
	if got := CurrentAgendaDecision(ev, nil); got != nil {
		t.Fatalf("expected nil, got %+v", got)
	}
	decisions := []AgendaDecision{
		{ID: 1, Key: "serie:uid-5", Decision: AgendaDecisionAttending, Source: AgendaDecisionOwnerSource},
		{ID: 2, Key: "evt:ev-5", Decision: AgendaDecisionDeclining, Source: "assistant"},
		{ID: 3, Key: "evt:ev-5", Decision: AgendaDecisionTentative, Source: AgendaDecisionOwnerSource, ValidTo: strPtr("2026-01-01T00:00:00Z")},
	}
	cur := CurrentAgendaDecision(ev, decisions)
	if cur == nil || cur.ID != 2 {
		t.Fatalf("expected occurrence ID 2 ignoring expired ID 3, got %+v", cur)
	}
	if DecisionWithoutOwner(nil) || !DecisionWithoutOwner(cur) {
		t.Error("unexpected DecisionWithoutOwner result")
	}
	if DecisionWithoutOwner(&AgendaDecision{Decision: AgendaDecisionAttending}) {
		t.Error("attending should not be without owner")
	}
	if OwnerStatedDecision(nil) != nil || OwnerStatedDecision(cur) != nil {
		t.Error("assistant decision should not count as owner-stated")
	}
	if OwnerStatedDecision(&decisions[0]) == nil {
		t.Error("owner source decision should be returned")
	}
}

func TestAgendaBlockToProposeForRemoval(t *testing.T) {
	if ok, _ := AgendaBlockToProposeForRemoval(true, false, false, nil, false); ok {
		t.Error("already removed should return false")
	}
	if ok, _ := AgendaBlockToProposeForRemoval(false, false, false, nil, true); ok {
		t.Error("cancelled block should return false")
	}
	if ok, _ := AgendaBlockToProposeForRemoval(false, true, false, nil, false); ok {
		t.Error("already proposed should return false")
	}
	if ok, _ := AgendaBlockToProposeForRemoval(false, false, true, nil, false); ok {
		t.Error("cancelled invitation should return false")
	}
	if ok, msg := AgendaBlockToProposeForRemoval(false, false, false, strPtr("declined"), false); !ok || msg == "" {
		t.Errorf("declined should propose removal: %t, %q", ok, msg)
	}
	if ok, msg := AgendaBlockToProposeForRemoval(false, false, false, strPtr(agendaAcceptedAnswer), false); !ok || msg == "" {
		t.Errorf("accepted should propose removal: %t, %q", ok, msg)
	}
}

func TestAttendeeLabelsAndImportantAttendees(t *testing.T) {
	labels := AttendeeLabels(strPtr("direction"), map[string]string{"posture_direction": "vp"})
	if !reflect.DeepEqual(labels, []string{"direction"}) {
		t.Errorf("deduplicated direction labels = %v", labels)
	}
	ext := AttendeeLabels(strPtr("externe"), nil)
	if !reflect.DeepEqual(ext, []string{"externe"}) {
		t.Errorf("externe label = %v", ext)
	}
	clientDir := AttendeeLabels(strPtr("client"), map[string]string{"posture_direction": "exec"})
	if !reflect.DeepEqual(clientDir, []string{"direction", "client"}) {
		t.Errorf("direction+client labels = %v", clientDir)
	}

	attendees := []AgendaAttendee{
		{Name: "Owner", IsOwner: true, Labels: []string{"direction"}},
		{Name: "Alice", Labels: []string{"direction", "client"}},
		{Name: "Bob", Labels: []string{"externe"}},
	}
	imp := ImportantAttendees(attendees)
	if len(imp) != 1 || imp[0].Name != "Alice" {
		t.Fatalf("ImportantAttendees = %+v, want [Alice]", imp)
	}
	formatted := ImportantAttendeeLabels(attendees)
	if !reflect.DeepEqual(formatted, []string{"Alice (leadership, client)"}) {
		t.Errorf("ImportantAttendeeLabels = %v", formatted)
	}
}
