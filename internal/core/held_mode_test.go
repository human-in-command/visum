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

func TestHeldByContextCommitment(t *testing.T) {
	tr, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	mandate := int64(3)
	for _, c := range []struct {
		held    string
		covered bool
		keeps   bool
	}{
		{SendProposal, true, true},
		{SendProposal, false, false},
		{SendAuto, true, true},
		{SendNever, true, false},
		{SendNever, false, false},
	} {
		whole := SendMode{Send: c.held}
		if c.covered {
			whole.CommitmentMandateID = &mandate
		}
		got := HeldByContext(SendMode{Send: SendAuto, CommitmentMandateID: &mandate}, whole)
		if got.Send != c.held || (got.CommitmentMandateID != nil) != c.keeps {
			t.Errorf("%s, covered %v: %s, mandate %v", c.held, c.covered, got.Send, got.CommitmentMandateID)
		}
		refused := len(CommitmentRefusals(CommitmentCheck{Commitment: CommitmentYes,
			Mandate: got.CommitmentMandateID != nil, Send: got.Send}, tr)) > 0
		if refused == c.keeps {
			t.Errorf("%s, covered %v: refused %v", c.held, c.covered, refused)
		}
	}
	if got := HeldByContext(SendMode{Send: SendAuto}, SendMode{Send: SendProposal, CommitmentMandateID: &mandate}); got.CommitmentMandateID != nil {
		t.Errorf("a mandate appeared: %v", got.CommitmentMandateID)
	}
}

func TestHeldByPreflightKeepsACoveredCommitment(t *testing.T) {
	mandate := int64(3)
	got := HeldByPreflight(SendMode{Send: SendAuto, CommitmentMandateID: &mandate},
		`{"envoi":"proposition","engagement_mandat_id":3}`)
	if got.Send != SendProposal || got.CommitmentMandateID == nil {
		t.Errorf("%s, mandate %v", got.Send, got.CommitmentMandateID)
	}
}

func TestWithDeclaredTopic(t *testing.T) {
	topic, kind := int64(4), ChannelMail
	rules := []SendRule{{ID: 1, Send: SendNever, TopicID: &topic}}
	ctx := SendContext{ChannelType: &kind}
	if got := WithDeclaredTopic(SendMode{Send: SendAuto}, rules, ctx, nil, MarkNinja); got.Send != SendAuto {
		t.Errorf("no declared topic: %s", got.Send)
	}
	if got := WithDeclaredTopic(SendMode{Send: SendAuto}, rules, ctx, &topic, MarkNinja); got.Send != SendNever {
		t.Errorf("a never on the declared topic: %s", got.Send)
	}
	if got := WithDeclaredTopic(SendMode{Send: SendNever}, nil, ctx, &topic, MarkNinja); got.Send != SendNever {
		t.Errorf("never loosened: %s", got.Send)
	}
}

func TestReplyUnderCalendarRules(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ mode, aimed, want string }{
		{SendAuto, SendNever, SendProposal},
		{SendAuto, SendProposal, SendProposal},
		{SendAuto, SendAuto, SendAuto},
		{SendProposal, SendNever, SendProposal},
		{SendNever, SendAuto, SendNever},
	} {
		if got := ReplyUnderCalendarRules(SendMode{Send: c.mode}, SendMode{Send: c.aimed}, tr); got.Send != c.want {
			t.Errorf("mode %s under calendar rules %s: %s, want %s", c.mode, c.aimed, got.Send, c.want)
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
	if got, want := AgendaContacts(CalendarReply, attendees), [][]int64{{7}}; !reflect.DeepEqual(got, want) {
		t.Errorf("a reply goes to the organizer alone: %v, want %v", got, want)
	}
}
