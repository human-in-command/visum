package core

import "testing"

func convertedRule(id int64, when FollowCondition) FollowRule {
	return FollowRule{
		ID: &id, Axis: "qualifier", Level: "mute", Origin: FollowOriginDefault,
		Conditions: &FollowConditions{When: when},
	}
}

var convertedUnknownGroup = FollowCondition{
	FactKnown: {FollowBool(false)}, FactOwnerParticipates: {FollowBool(false)},
}

// visum#960: with no rule, none of the four old silences is mute.
func TestNothingIsMuteWithoutARule(t *testing.T) {
	for name, f := range map[string]FollowFeatures{
		"machine":       {AuthorNature: "machine", Known: true},
		"promotion":     {SourceClass: SourceClassOther},
		"unknown copy":  {OwnerRole: "cc"},
		"unknown group": {ChannelType: ChannelTypeGroupChat},
		"refusal":       {MeetingAnswer: true, AuthorNature: "machine"},
	} {
		if level := DefaultFollowLevel(f); level == "mute" {
			t.Errorf("%s: mute without a rule", name)
		}
	}
	ctx := TriageContext{ChannelType: ChannelMail, Known: map[int64]bool{}, SourceClass: SourceClassOther}
	got := ProcessingStateOf(triageMsg("nouveau"), nil, ctx)
	if got.State != StateToHandle || got.Cause != "first_contact" || got.Level != "checkpoint" {
		t.Fatalf("promotion is a first contact at the checkpoint: %+v", got)
	}
}

// visum#960: only an acceptance without text stays hidden, and what was collected before the upgrade stays as it was.
func TestAnswersWithoutText(t *testing.T) {
	ctx := TriageContext{ChannelType: ChannelMail, Known: map[int64]bool{}}
	for _, kind := range []string{"declined", "tentative"} {
		m := triageMsg("nouveau")
		m.MeetingResponse, m.AuthorNature = kind, "machine"
		got := ProcessingStateOf(m, nil, ctx)
		if got.State != StateToHandle || got.Level != "checkpoint" {
			t.Fatalf("%s: %+v", kind, got)
		}
		old := ctx
		old.AnswerFromBeforeDefaults = true
		if got := ProcessingStateOf(m, nil, old); got.State != StateInformational {
			t.Fatalf("%s from before: %+v", kind, got)
		}
		muted := ctx
		muted.Level, muted.LevelIsDefault = "mute", true
		if got := ProcessingStateOf(m, nil, muted); got.State != StateToHandle {
			t.Fatalf("%s: a converted rule does not hide it: %+v", kind, got)
		}
	}
}

// A converted rule comes after every rule somebody set, wider or narrower, negative priority included.
func TestConvertedRulesComeLast(t *testing.T) {
	lowest, person, domain := int64(-5), int64(7), "example.com"
	converted := convertedRule(1, FollowCondition{FactNature: {FollowText("machine")}})
	message := FollowMessageFeatures{AuthorPersonID: &person, AuthorNature: "machine", AuthorMail: "a@example.com",
		ChannelType: ChannelMail}
	for name, held := range map[string]FollowRule{
		"wider":             {Axis: "source_type", Target: "mailbox", Level: "follow"},
		"narrower":          {Axis: "sender", PersonID: &person, Level: "watch"},
		"domain":            {Axis: "domain", Target: domain, Level: "mute"},
		"negative priority": {Axis: "source_type", Target: "mailbox", Level: "follow", Priority: &lowest},
	} {
		id := int64(9)
		held.ID = &id
		res := ResolveReceivedFollow([]FollowRule{converted, held}, message, "")
		if res.Rule == nil || *res.Rule.ID != id {
			t.Errorf("%s: the converted rule won", name)
		}
	}
	claimed := converted
	claimed.Priority = &lowest
	if claimed.IsDefault() {
		t.Error("a priority claims a converted rule")
	}
}

// The owner writing later in a group counts for a converted rule as it did for the triage before.
func TestConvertedGroupRuleReadsLaterWritings(t *testing.T) {
	out := false
	rules := []FollowRule{convertedRule(1, convertedUnknownGroup)}
	m := FollowMessageFeatures{ChannelType: ChannelTypeGroupChat, Known: &out, OwnerParticipates: &out}
	if res, _ := ResolveFollowOfStored(rules, m, false); res.Level != "mute" {
		t.Fatalf("silent group: %+v", res)
	}
	if res, _ := ResolveFollowOfStored(rules, m, true); res.Rule != nil {
		t.Fatalf("the owner takes part: %+v", res)
	}
}

// An explanation never names a converted rule that was set aside.
func TestExplanationLeavesOutRulesSetAside(t *testing.T) {
	rules := []FollowRule{convertedRule(1, FollowCondition{FactNature: {FollowText("machine")}})}
	m := triageMsg("nouveau")
	if got := RulesThatExplain(rules, m, "agenda"); len(got) != 0 {
		t.Fatalf("agenda change: %+v", got)
	}
	m.MeetingResponse = "declined"
	if got := RulesThatExplain(rules, m, ChannelMail); len(got) != 0 {
		t.Fatalf("refusal: %+v", got)
	}
	m.Body = "I cannot come."
	if got := RulesThatExplain(rules, m, ChannelMail); len(got) != 1 {
		t.Fatalf("an answer with a comment: %+v", got)
	}
}

// A meeting cancelled by an organizer declared a list is still recorded: the converted rule says nothing of it.
func TestConvertedRuleKeepsAgendaChanges(t *testing.T) {
	rules := []FollowRule{convertedRule(1, FollowCondition{FactNature: {FollowText("liste")}})}
	event := FollowMessageFeatures{ChannelType: "agenda", AuthorNature: "liste", EventType: "cancellation"}
	res := ResolveFollowRule(rules, event, "")
	if res.Rule != nil {
		t.Fatalf("converted rule read on an event: %+v", res)
	}
	if got := MeetingChangeOutcome("cancelled", true, res.Level, res.Rule != nil); got == "" {
		t.Fatal("the cancellation is not recorded")
	}
}

// An exchange with a machine still wakes, and a converted rule decides no group.
func TestConvertedRuleSilencesNoExchange(t *testing.T) {
	machine := int64(4)
	rules := []FollowRule{convertedRule(1, FollowCondition{FactNature: {FollowText("machine")}})}
	chat := FollowMessageFeatures{ChannelType: ChannelTypeChat1a1, AuthorNature: "machine"}
	if !InterlocutorCanWakeExchange(rules, &machine, chat) || !ConversationCanWakeExchange(rules, chat) {
		t.Error("an exchange the owner takes part in wakes as before")
	}
	if FollowGroupDecided(rules, chat) {
		t.Error("a converted rule is no decision")
	}
}
