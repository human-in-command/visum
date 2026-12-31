package core

import "testing"

func TestMeetingIsOpenedByCalendarRulesInviteeByInvitee(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	agenda, ana, team := ChannelAgenda, int64(1), int64(7)
	channel, mandate, active := int64(3), int64(9), MandateStateActive
	rule := func(id int64, send string, typ *string, person, group *int64) SendRule {
		return SendRule{ID: id, Send: send, Mark: MarkNinja, ChannelType: typ, PersonID: person, GroupID: group,
			MandateID: &mandate, MandateState: &active, MandateCommitment: true}
	}
	known := SendInterlocutor{PersonID: &ana}
	member := SendInterlocutor{Groups: []int64{team}}
	unknown := SendInterlocutor{}
	for _, c := range []struct {
		name  string
		rules []SendRule
		who   []SendInterlocutor
		want  string
	}{
		{"calendar rule on the person", []SendRule{rule(1, SendAuto, &agenda, &ana, nil)}, []SendInterlocutor{known}, SendAuto},
		{"calendar rule on the group", []SendRule{rule(1, SendAuto, &agenda, nil, &team)}, []SendInterlocutor{member}, SendAuto},
		{"untyped rule opens nothing", []SendRule{rule(1, SendAuto, nil, &ana, nil)}, []SendInterlocutor{known}, SendNever},
		{"untyped rule tightens", []SendRule{rule(1, SendAuto, &agenda, nil, nil), rule(2, SendProposal, nil, &ana, nil)},
			[]SendInterlocutor{known}, SendProposal},
		{"known then unknown", []SendRule{rule(1, SendAuto, &agenda, &ana, nil)}, []SendInterlocutor{known, unknown},
			SendNever},
		{"unknown then known", []SendRule{rule(1, SendAuto, &agenda, &ana, nil)}, []SendInterlocutor{unknown, known},
			SendNever},
		{"one auto, one proposal", []SendRule{rule(1, SendAuto, &agenda, &ana, nil), rule(2, SendProposal, &agenda, nil, &team)},
			[]SendInterlocutor{known, member}, SendProposal},
		{"a general calendar rule covers the rest", []SendRule{rule(1, SendAuto, &agenda, nil, nil)},
			[]SendInterlocutor{known, unknown}, SendAuto},
	} {
		got := SendMode{}
		for i, who := range c.who {
			ctx := SendContext{ChannelID: &channel, ChannelType: &agenda, Interlocutors: []SendInterlocutor{who}}
			one := MeetingContactMode(ResolveSendMode(CalendarRules(c.rules, &channel), ctx, MarkNinja),
				ResolveSendMode(c.rules, ctx, MarkNinja), CommitmentYes, tr)
			if i == 0 {
				got = one
				continue
			}
			got = HeldByContext(got, one)
		}
		if got.Send != c.want {
			t.Errorf("%s: %s, want %s", c.name, got.Send, c.want)
		}
	}
}
