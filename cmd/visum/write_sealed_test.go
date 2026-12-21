package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestFirstAddressees(t *testing.T) {
	first := &firstSend{ids: []int64{1, 2}}
	pseudo := &firstSend{ids: []int64{3}, pseudo: true}
	for name, c := range map[string]struct {
		first       *firstSend
		channelType string
		want        []int64
	}{
		"reply":            {nil, core.ChannelTypeChat1a1, nil},
		"existing group":   {first, core.ChannelTypeGroupChat, nil},
		"existing one":     {first, core.ChannelTypeChat1a1, []int64{1, 2}},
		"mail":             {first, core.ChannelMail, []int64{1, 2}},
		"group to create":  {pseudo, core.ChannelTypeGroupChat, []int64{3}},
		"single to create": {pseudo, core.ChannelTypeChat1a1, []int64{3}},
	} {
		if got := firstAddressees(c.first, c.channelType); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}

func TestCalendarTargets(t *testing.T) {
	organizer, guest := int64(1), int64(2)
	event := &core.AgendaEvent{OrganizerID: &organizer}
	participants := []store.EventParticipant{{PersonID: &guest, Mail: "guest@example.com"}}
	invitees := []core.CalendarInvitee{{Address: "invitee@example.com"}}

	ids, addresses := calendarTargets(core.CalendarReply, event, participants, nil)
	if !slices.Equal(ids, []int64{1}) || len(addresses) != 0 {
		t.Errorf("reply reaches the organizer alone, got %v %v", ids, addresses)
	}
	ids, addresses = calendarTargets(core.CalendarModify, event, participants, invitees)
	if !slices.Equal(ids, []int64{1, 2}) ||
		!slices.Equal(addresses, []string{"guest@example.com", "invitee@example.com"}) {
		t.Errorf("modify reaches everyone, got %v %v", ids, addresses)
	}
}

func TestSealedGateRefusals(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	recipients := core.MailRecipients{To: []string{"Sealed@example.com"}}
	refused := map[string]error{
		"send":  sendSealedRefusal(false, true, tr),
		"first": sendSealedRefusal(true, true, tr),
		"mail":  mailSealedRefusal(recipients, []string{"sealed@example.com"}, tr),
	}
	for name, err := range refused {
		var refusal *core.RefusalsError
		if !errors.As(err, &refusal) {
			t.Errorf("%s: got %v, want a refusal", name, err)
		}
	}
	for name, err := range map[string]error{
		"send":  sendSealedRefusal(false, false, tr),
		"first": sendSealedRefusal(true, false, tr),
		"mail":  mailSealedRefusal(recipients, nil, tr),
	} {
		if err != nil {
			t.Errorf("%s: an unsealed target is refused: %v", name, err)
		}
	}
}
