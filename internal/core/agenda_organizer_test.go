package core

import "testing"

func TestAutomaticAnswerToAnUnknownOrganizerAwaitsAgreement(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	id := int64(7)
	for _, c := range []struct {
		name      string
		owner     bool
		person    *int64
		mail      string
		operation string
		send      string
	}{
		{"known by person", false, &id, "", CalendarReply, SendAuto},
		{"known by address without a person", false, nil, "who@example.org", CalendarReply, SendAuto},
		{"the owner organizes", true, nil, "", CalendarReply, SendAuto},
		{"no address", false, nil, "  ", CalendarReply, SendProposal},
		{"a URI is no address", false, nil, "urn:x-name:who", CalendarReply, SendProposal},
		{"another operation", false, nil, "", CalendarMeeting, SendAuto},
	} {
		unknown := OrganizerUnknown(c.owner, c.person, c.mail)
		if got := HoldUnknownOrganizer(SendMode{Send: SendAuto}, c.operation, unknown, tr).Send; got != c.send {
			t.Errorf("%s: %s, want %s", c.name, got, c.send)
		}
	}
	if got := HoldUnknownOrganizer(SendMode{Send: SendNever}, CalendarReply, true, tr).Send; got != SendNever {
		t.Errorf("never: %s", got)
	}
}
