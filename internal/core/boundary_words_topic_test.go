package core

import "testing"

func TestAgendaTopicReadsInEnglish(t *testing.T) {
	for stored, want := range map[string]string{
		"agenda : repondre": "calendar: reply",
		"agenda : reunion":  "calendar: meeting",
		"calendar: create":  "calendar: create",
		"agenda : budget":   "agenda : budget",
	} {
		if got := PublicTopicText(stored); got != want {
			t.Errorf("%q: %q", stored, got)
		}
	}
	if got := AgendaDefaultTopic(CalendarDelete); got != "calendar: delete" || !IsTechnicalTopic(got) {
		t.Errorf("default topic %q", got)
	}
}
