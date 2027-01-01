package core

import (
	"slices"
	"testing"
)

func TestStoredWordsPrintInEnglish(t *testing.T) {
	tr, err := NewTranslator(DefaultLanguage)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ key, stored, printedKey, printed string }{
		{"etat_precedent", LearningStateIssued, "previous_state", "issued"},
		{"etat_precedent", LearningStatePostponed, "previous_state", "postponed"},
		{"etat_precedent", LearningStateIgnored, "previous_state", "ignored"},
		{"type", "chemin", "type", "path"},
		{"type", "fil", "type", "thread"},
		{"type", "depot", "type", "repo"},
		{"type", "compte_rendu", "type", "report"},
		{"type", identityPhone, "type", "phone"},
		{"type", identityAccount, "type", "account_id"},
		{"type", identityMessaging, "type", "messaging_id"},
		{"role", InviteeRequired, "role", "required"},
		{"role", InviteeOptional, "role", "optional"},
		{"role", "ressource", "role", "resource"},
		{"role", "organisateur", "role", "organizer"},
		{"arret", "termine", "stop", "finished"},
		{"arret", RefetchStop429, "stop", "rate_limited"},
		{"arret", "echecs_repetes", "stop", "repeated_failures"},
		{"arret", RefetchStopErrors, "stop", "failures"},
		{"arret", RefetchStopBudget, "stop", "budget"},
		{"action", "fermer", "action", "close"},
		{"action", "reporter", "action", "move"},
	} {
		object := Translate(ObjectValue(NewOrderedObject(Field{Key: c.key, Value: StringValue(c.stored)})), tr)
		got, ok := object.Object.Get(c.printedKey)
		if !ok || got.Text != c.printed {
			t.Errorf("%s=%s is printed %+v, want %s=%s", c.key, c.stored, object.Object.Fields(), c.printedKey, c.printed)
		}
	}
	labels := PublicAttendeeLabels([]string{"direction", "externe", "client"}) //nolint:misspell // stored categories
	if !slices.Equal(labels, []string{"leadership", "external", "client"}) {
		t.Errorf("labels: %v", labels)
	}
}

func TestLinkedObjectsPrintAsScopes(t *testing.T) {
	for _, table := range ScopeTables {
		printed := PublicObjectRef(table + ":7")
		back, id, err := ParseScopeRef(printed)
		if err != nil || back != table || id != 7 {
			t.Errorf("%s is printed %s, read back %s:%d %v", table, printed, back, id, err)
		}
	}
	for stored, printed := range map[string]string{"dossier:1": "case:1", "personne:2": "person:2", "envoi:3": "send:3"} {
		if got := PublicObjectRef(stored); got != printed {
			t.Errorf("%s is printed %s, want %s", stored, got, printed)
		}
	}
}

func TestTheSealOfAMeetingKeepsTheStoredWords(t *testing.T) {
	write := CalendarWrite{Operation: CalendarMeeting, Fields: CalendarFields{Subject: strPtr("Kick-off"),
		Start: strPtr("2026-11-06T13:00:00Z"), End: strPtr("2026-11-06T14:00:00Z"), ShownAs: strPtr("busy"),
		Teams: boolPtr(true), Invitees: []CalendarInvitee{{"zoe@example.org", InviteeOptional},
			{"ida@example.com", InviteeRequired}, {"bob@example.com", InviteeRequired}}}}
	seal, err := SealCalendarWrite(write)
	if err != nil || seal != "ec160575083911f2ffa9659018833c8d9d2f254ef71963ce7d6c4e9b06d9c55c" {
		t.Fatalf("the seal of the meeting moved: %s %v", seal, err)
	}
}
