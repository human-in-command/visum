package core

import (
	"slices"
	"strings"
	"testing"
)

func declaredContext(t *testing.T, text string) OrderedObject {
	t.Helper()
	stored, _, ok := ParseConfirmContext(text)
	if !ok {
		t.Fatalf("context %q does not read", text)
	}
	return stored
}

func TestReadDeclaredCalendar(t *testing.T) {
	stored := declaredContext(t, `{"agenda":{"operation":"reunion","reponse":null,"invites":[{"adresse":"a@x.example","role":"requis"},{"adresse":1},"x"]}}`) //nolint:misspell // stored keys shared with Python
	got := ReadDeclaredCalendar(stored)
	if got.Operation != CalendarMeeting || got.Answer != nil || !slices.Equal(got.Invitees, []CalendarInvitee{{"a@x.example", InviteeRequired}}) {
		t.Errorf("declared %+v", got)
	}
	reply := ReadDeclaredCalendar(declaredContext(t, `{"agenda":{"operation":"repondre","reponse":"accepter"}}`)) //nolint:misspell // stored keys shared with Python
	if reply.Operation != CalendarReply || reply.Answer == nil || *reply.Answer != CalendarAnswerAccept {
		t.Errorf("declared reply %+v", reply)
	}
	if empty := ReadDeclaredCalendar(declaredContext(t, `{}`)); empty.Operation != "" || empty.Answer != nil || len(empty.Invitees) != 0 {
		t.Errorf("no declaration %+v", empty)
	}
}

func TestCheckConfirmAnswerRefusesAnotherAnswer(t *testing.T) {
	tr := mustTranslator(t, "en")
	declared := DeclaredCalendar{Operation: CalendarReply, Answer: strPtr(CalendarAnswerAccept)}
	if CheckConfirmAnswer(declared, CalendarAnswerAccept, tr) != nil {
		t.Error("the declared answer is accepted")
	}
	err := CheckConfirmAnswer(declared, CalendarAnswerDecline, tr)
	if err == nil || !strings.Contains(err.Error(), CalendarAnswerDecline) || !strings.Contains(err.Error(), CalendarAnswerAccept) {
		t.Errorf("another answer must be refused: %v", err)
	}
	if CheckConfirmAnswer(DeclaredCalendar{Operation: CalendarReply}, CalendarAnswerAccept, tr) == nil {
		t.Error("a reply that declared no answer matches none")
	}
	if CheckConfirmAnswer(DeclaredCalendar{Operation: CalendarCreate}, CalendarAnswerDecline, tr) != nil {
		t.Error("an answer only binds a reply")
	}
}

func TestCheckConfirmInviteesRefusesAnyDifference(t *testing.T) {
	tr := mustTranslator(t, "en")
	declared := []CalendarInvitee{{"a@x.example", InviteeRequired}, {"b@x.example", InviteeOptional}}
	if CheckConfirmInvitees(declared, slices.Clone(declared), tr) != nil {
		t.Error("the same invitees are accepted")
	}
	for name, given := range map[string][]CalendarInvitee{
		"an extra one":   {{"a@x.example", InviteeRequired}, {"b@x.example", InviteeOptional}, {"c@x.example", InviteeRequired}},
		"a missing one":  {{"a@x.example", InviteeRequired}},
		"another role":   {{"a@x.example", InviteeRequired}, {"b@x.example", InviteeRequired}},
		"nobody at all":  {},
		"another person": {{"a@x.example", InviteeRequired}, {"z@x.example", InviteeOptional}},
	} {
		err := CheckConfirmInvitees(declared, given, tr)
		if err == nil {
			t.Errorf("%s must be refused", name)
			continue
		}
		checkSentence(t, name, err.Error())
	}
}
