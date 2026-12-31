package core

import (
	"reflect"
	"testing"
)

func TestHeldByPreflight(t *testing.T) {
	mandate := int64(3)
	for _, c := range []struct {
		now, stored, want string
		keeps             bool
	}{
		{SendAuto, `{"envoi":"proposition"}`, SendProposal, false},
		{SendAuto, `{"envoi":"jamais"}`, SendNever, false},
		{SendProposal, `{"envoi":"auto","engagement_mandat_id":3}`, SendProposal, true},
		{SendNever, `{"envoi":"auto","engagement_mandat_id":3}`, SendNever, true},
		{SendAuto, `{"envoi":"auto","engagement_mandat_id":3}`, SendAuto, true},
		{SendAuto, `{"envoi":"auto"}`, SendAuto, false},
		{SendAuto, "", SendAuto, true},
	} {
		got := HeldByPreflight(SendMode{Send: c.now, CommitmentMandateID: &mandate}, c.stored)
		if got.Send != c.want || (got.CommitmentMandateID != nil) != c.keeps {
			t.Errorf("%s held by %q = %s, mandate %v", c.now, c.stored, got.Send, got.CommitmentMandateID)
		}
	}
}

func TestAgendaContacts(t *testing.T) {
	id := int64(7)
	attendees := []AgendaAttendee{
		{Role: "organisateur", PersonID: &id}, {IsOwner: true}, {PersonID: &id}, {},
	}
	if got, want := AgendaContacts(CalendarMeeting, attendees), [][]int64{{7}, nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("contacts %v, want %v", got, want)
	}
	if got := AgendaContacts(CalendarReply, attendees); got != nil {
		t.Errorf("a reply goes to the organizer alone: %v", got)
	}
}
