package core

import (
	"strings"
	"testing"
)

func TestCommitmentNeverSaysWhereItComesFrom(t *testing.T) {
	tr := mustTranslator(t, "en")
	tr.Prog = "visum"
	person, mandate, calendar, active := int64(7), int64(3), ChannelAgenda, MandateStateActive
	byPerson := SendRule{ID: 4, Send: SendNever, Mark: MarkNinja, PersonID: &person}
	byType := SendRule{ID: 9, Send: SendProposal, Mark: MarkNinja, ChannelType: &calendar,
		MandateID: &mandate, MandateState: &active, MandateCommitment: true}
	who := SendContext{ChannelType: &calendar, Interlocutors: []SendInterlocutor{{PersonID: &person}}}
	modeOf := func(rules ...SendRule) SendMode {
		return CalendarModeFor(ResolveSendMode(rules, who, MarkNinja), CommitmentYes, CalendarCreate, nil, tr)
	}
	refusal := func(mode SendMode) (string, string) {
		byDefault, rule := mode.NeverCause()
		got := CommitmentRefusals(CommitmentCheck{Action: PreflightActionAgenda, Commitment: CommitmentYes,
			Send: mode.Send, NeverDefault: byDefault, NeverRuleID: rule}, tr)
		if len(got) != 1 || got[0].Fix == nil {
			t.Fatalf("%+v", got)
		}
		return got[0].Reason, *got[0].Fix
	}
	hidden := byPerson
	hidden.Hidden = true
	proposed := SendMode{Send: SendProposal}
	for _, c := range []struct {
		name, says string
		mode       SendMode
		command    bool
	}{
		{"coded default", "by default", modeOf(), true},
		{"rule of the owner, which a mandate by type does not lift", "rule 4 that the owner set", modeOf(byPerson, byType), false},
		{"hidden rule", "a rule the owner set", modeOf(hidden), false},
		{"rule on an invitee", "rule 4 that the owner set", HeldByContext(proposed, modeOf(byPerson)), false},
		{"rule on an invitee, default for the rest", "rule 4 that the owner set", HeldByContext(modeOf(), modeOf(byPerson)), false},
		{"default on an invitee", "by default", HeldByContext(proposed, modeOf()), true},
		{"pre-flight", "a rule the owner set", HeldByPreflight(proposed, `{"envoi":"jamais"}`), false},
		{"recipient the key does not see", "a rule the owner set", HeldByUnseen(proposed, modeOf(byPerson)), false},
	} {
		reason, fix := refusal(c.mode)
		if !strings.Contains(reason, c.says) || strings.Contains(fix, "mandate set") != c.command ||
			(!c.command && strings.Contains(fix, "`")) {
			t.Errorf("%s: %q, %q", c.name, reason, fix)
		}
	}
}
