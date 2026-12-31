package store

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestShownAttendeesUnderSeal(t *testing.T) {
	seal := &agendaSeal{sealed: core.NewSealedPartySet()}
	seal.sealed.Add(2, "sam@closed.org", "Sam Closed")
	got := seal.shownAttendees(core.AgendaEvent{}, []core.AgendaAttendee{
		{Name: "Sam", IsOwner: true},
		{Name: "sam@closed.org", Address: "urn:x-name:sam"},
		{Name: "Sam"},
		{Name: "Lee", Address: "lee@example.org"},
	})
	if len(got) != 2 || !got[0].IsOwner || got[1].Name != "Lee" {
		t.Errorf("%+v", got)
	}
}
