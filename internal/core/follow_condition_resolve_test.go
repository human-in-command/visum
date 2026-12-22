// The condition rules resolve as one-axis rules did (visum#805), then add precedence by priority and an
// explanation.
package core

import (
	"slices"
	"strings"
	"testing"
)

func asConditionRules(rules []FollowRule) []FollowConditionRule {
	out := []FollowConditionRule{}
	for _, rule := range rules {
		if converted, ok := FollowConditionRuleOf(rule); ok {
			out = append(out, converted)
		}
	}
	return out
}

// resolveByAxis is the resolution as it was before the condition model (visum#26): `urgent` first,
// then the axis order, a channel type before a kind, the most attentive level, the lowest id. It is the
// oracle of the equivalence.
func resolveByAxis(rules []FollowRule, m FollowMessageFeatures, defaultLevel string) FollowResolution {
	touched := []FollowRule{}
	for _, rule := range rules {
		if FollowRuleTouches(rule, m) {
			touched = append(touched, rule)
		}
	}
	rank := func(r FollowRule) []int {
		urgent, precision, id := 1, 0, 0
		if r.Level == "urgent" {
			urgent = 0
		}
		if r.Axis == "source_type" && slices.Contains(FollowSourceKinds, r.Target) {
			precision = 1
		}
		if r.ID != nil {
			id = int(*r.ID)
		}
		return []int{urgent, slices.Index(FollowAxes, r.Axis), precision, slices.Index(FollowLevels, r.Level), id}
	}
	slices.SortStableFunc(touched, func(a, b FollowRule) int { return slices.Compare(rank(a), rank(b)) })
	if len(touched) == 0 {
		return FollowResolution{Level: defaultLevel}
	}
	return FollowResolution{Level: touched[0].Level, Rule: &touched[0]}
}

func assertSameResolution(t *testing.T, rules []FollowRule, m FollowMessageFeatures, defaultLevel string) {
	t.Helper()
	old := resolveByAxis(rules, m, defaultLevel)
	if now := ResolveFollowRule(rules, m, defaultLevel); now.Level != old.Level || (now.Rule == nil) != (old.Rule == nil) {
		t.Errorf("rules %+v on %+v: before %s %+v, now %s %+v", rules, m, old.Level, old.Rule, now.Level, now.Rule)
	}
	got := ResolveFollowConditions(asConditionRules(rules), FollowFactsOf(m), defaultLevel)
	sameRule := (old.Rule == nil) == (got.Winner == nil)
	if sameRule && old.Rule != nil {
		sameRule = (old.Rule.ID == nil) == (got.Winner.ID == nil) && (old.Rule.ID == nil || *old.Rule.ID == *got.Winner.ID)
	}
	if old.Level != got.Level || !sameRule {
		t.Errorf("rules %+v on %+v: today %s %+v, conditions %s %+v", rules, m, old.Level, old.Rule, got.Level, got.Winner)
	}
}

// The cases of the tests of ResolveFollowRule, then every ordered pair of one-axis rules on several
// messages. A class rule ties with a channel type and beats a kind, in both resolvers.
func TestFollowConditionsEquivalentToOneAxisRules(t *testing.T) {
	features := FollowMessageFeatures{AuthorPersonID: followPtr(3), ChannelID: followPtr(5)}
	senderWatch := FollowRule{ID: followPtr(1), Axis: "sender", PersonID: followPtr(3), Level: "watch"}
	convFollow := FollowRule{ID: followPtr(2), Axis: "conversation", ConversationID: followPtr(5), Level: "follow"}
	assertSameResolution(t, []FollowRule{convFollow, senderWatch}, features, "mute")
	urgentTopic := FollowRule{ID: followPtr(3), Axis: "topic", TopicID: followPtr(7), Level: "urgent"}
	features.TopicID = followPtr(7)
	assertSameResolution(t, []FollowRule{senderWatch, urgentTopic}, features, "mute")
	narrow := FollowRule{ID: followPtr(4), Axis: "source_type", Target: "chat_1a1", Level: "watch"}
	kind := FollowRule{ID: followPtr(5), Axis: "source_type", Target: "instant_messaging", Level: "follow"}
	assertSameResolution(t, []FollowRule{kind, narrow}, FollowMessageFeatures{ChannelType: "chat_1a1"}, "mute")
	assertSameResolution(t, nil, features, "checkpoint")

	rules := []FollowRule{
		senderWatch, convFollow, urgentTopic, narrow, kind,
		{ID: followPtr(6), Axis: "domain", Target: "@Fixture.Example", Level: "mute"},
		{ID: followPtr(7), Axis: "team", Target: "team-a", Level: "checkpoint"},
		{ID: followPtr(8), Axis: "account", AccountID: followPtr(9), Level: "follow"},
		{ID: followPtr(9), Axis: "event_change", Target: "any", Level: "watch"},
		{ID: followPtr(10), Axis: "event_change", Target: "cancelled", Level: "mute"},
		{ID: followPtr(11), Axis: "source_type", Target: "other", Level: "mute"},
		{ID: followPtr(12), Axis: "source_type", Target: "conversation_mail", Level: "follow"},
		{ID: followPtr(13), Axis: "source_type", Target: "mailbox", Level: "urgent"},
		{ID: followPtr(14), Axis: "source_type", Target: "calendar", Level: "follow"},
		{ID: followPtr(15), Axis: "keyword", Target: "fixture", Level: "urgent"},
		{Axis: "topic", TopicID: followPtr(7), Level: "mute", Implicit: "do_not_handle"},
	}
	messages := []FollowMessageFeatures{
		{AuthorPersonID: followPtr(3), ChannelID: followPtr(5), TopicID: followPtr(7), AccountID: followPtr(9),
			AuthorMail: "someone@fixture.example", ChannelType: "conversation_mail", SourceClass: "other"},
		{AuthorPersonID: followPtr(3), ChannelID: followPtr(5), ChannelType: "canal_equipe", ExternalRef: "team-a/chat-1"},
		{ChannelType: "chat_1a1", SocialNetwork: true, TopicID: followPtr(7)},
		{ChannelType: "agenda", EventType: "agenda_annule", AccountID: followPtr(9)}, //nolint:misspell // stored message type
	}
	for _, m := range messages {
		for _, a := range rules {
			for _, b := range rules {
				assertSameResolution(t, []FollowRule{a, b}, m, "checkpoint")
			}
		}
	}
}

func conditionRule(id int64, level string, when FollowCondition) FollowConditionRule {
	return FollowConditionRule{ID: followPtr(id), Level: level, When: when}
}

func TestFollowConditionsEveryFactTypeListAndUnknown(t *testing.T) {
	facts := FollowFacts{
		FactGroup: {FollowID(2), FollowID(4)}, FactNature: {FollowText("humain")}, //nolint:misspell // stored nature
		FactKnown: {FollowBool(false)}, FactDomain: {FollowText("fixture.example")}, FactTeam: {FollowText("team-a")},
	}
	cases := []struct {
		name string
		when FollowCondition
		want bool
	}{
		{"id, one of the message's groups", FollowCondition{FactGroup: {FollowID(4)}}, true},
		{"list OR", FollowCondition{FactDomain: {FollowText("other.example"), FollowText("fixture.example")}}, true},
		{"keys AND", FollowCondition{FactTeam: {FollowText("team-a")}, FactKnown: {FollowBool(true)}}, false},
		{"enum", FollowCondition{FactNature: {FollowText("humain")}}, true}, //nolint:misspell // stored nature
		{"bool false", FollowCondition{FactKnown: {FollowBool(false)}}, true},
		{"absent bool is not false", FollowCondition{FactMentionsOwner: {FollowBool(false)}}, false},
		{"absent id", FollowCondition{FactPerson: {FollowID(1)}}, false},
		{"empty condition", FollowCondition{}, false},
	}
	for _, tc := range cases {
		if got := tc.when.Holds(facts); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
	// An absent fact never satisfies an unless: the rule still applies.
	rule := conditionRule(1, "mute", FollowCondition{FactTeam: {FollowText("team-a")}})
	rule.Unless = []FollowCondition{{FactMentionsOwner: {FollowBool(true)}}}
	if got := ResolveFollowConditions([]FollowConditionRule{rule}, facts, "follow"); got.Level != "mute" {
		t.Fatalf("an unknown fact never excludes: %+v", got)
	}
}

func TestFollowConditionsPrecedence(t *testing.T) {
	facts := FollowFacts{
		FactPerson: {FollowID(3)}, FactChannelType: {FollowText("chat_1a1")},
		FactChannelKind: {FollowText("instant_messaging")}, FactKnown: {FollowBool(true)},
		FactSourceClass: {FollowText("other")},
	}
	person := FollowCondition{FactPerson: {FollowID(3)}}
	kind := FollowCondition{FactChannelKind: {FollowText("instant_messaging")}}
	channelType := FollowCondition{FactChannelType: {FollowText("chat_1a1")}}
	class := FollowCondition{FactSourceClass: {FollowText("other")}}
	qualifier := FollowCondition{FactKnown: {FollowBool(true)}}
	withPriority := func(r FollowConditionRule, p int64) FollowConditionRule {
		r.Priority = &p
		return r
	}
	cases := []struct {
		name  string
		a, b  FollowConditionRule
		winID int64
		by    string
	}{
		{"priority beats urgent", conditionRule(1, "urgent", person), withPriority(conditionRule(2, "mute", qualifier), -5), 2, FollowByPriority},
		{"the higher priority", withPriority(conditionRule(1, "urgent", person), 1), withPriority(conditionRule(2, "mute", qualifier), 2), 2, FollowByPriority},
		{"equal priority, then urgent", withPriority(conditionRule(1, "mute", person), 1), withPriority(conditionRule(2, "urgent", qualifier), 1), 2, FollowByUrgent},
		{"equal priority, then anchor", withPriority(conditionRule(1, "follow", qualifier), 1), withPriority(conditionRule(2, "mute", person), 1), 2, FollowByAnchor},
		{"qualifiers only rank last", conditionRule(1, "follow", qualifier), conditionRule(2, "mute", kind), 2, FollowByAnchor},
		{"a class beats a kind", conditionRule(1, "follow", kind), conditionRule(2, "mute", class), 2, FollowByAnchor},
		{"a class ties with a type, then level", conditionRule(1, "mute", class), conditionRule(2, "follow", channelType), 2, FollowByLevel},
		{"a class ties with a type, then id", conditionRule(2, "mute", class), conditionRule(1, "mute", channelType), 1, FollowByID},
		{"more facts", conditionRule(1, "follow", person), conditionRule(2, "mute", FollowCondition{
			FactPerson: {FollowID(3)}, FactKnown: {FollowBool(true)}}), 2, FollowBySize},
	}
	for _, tc := range cases {
		got := ResolveFollowConditions([]FollowConditionRule{tc.a, tc.b}, facts, "checkpoint")
		if got.Winner == nil || *got.Winner.ID != tc.winID || len(got.Outranked) != 1 || got.Outranked[0].By != tc.by {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
}

func TestFollowConditionsExplanationAndText(t *testing.T) {
	facts := FollowFacts{
		FactPerson: {FollowID(3)}, FactDomain: {FollowText("shop.example")}, FactSourceClass: {FollowText("other")},
	}
	winner := conditionRule(1, "mute", FollowCondition{
		FactSourceClass: {FollowText("other")}, FactDomain: {FollowText("shop.example"), FollowText("shop.test")}})
	winner.Unless = []FollowCondition{{FactPerson: {FollowID(8)}}}
	beaten := conditionRule(2, "follow", FollowCondition{FactSourceClass: {FollowText("other")}})
	excluded := conditionRule(3, "urgent", FollowCondition{FactDomain: {FollowText("shop.example")}})
	excluded.Unless = []FollowCondition{{FactTeam: {FollowText("team-a")}}, {FactPerson: {FollowID(3)}}}
	got := ResolveFollowConditions([]FollowConditionRule{beaten, excluded, winner}, facts, "follow")
	if got.Level != "mute" || *got.Winner.ID != 1 {
		t.Fatalf("winner: %+v", got)
	}
	if len(got.Matched) != 2 || got.Matched[0].Fact != FactDomain ||
		!slices.Equal(got.Matched[0].Values, []FollowValue{FollowText("shop.example")}) {
		t.Fatalf("matched, with the message's values: %+v", got.Matched)
	}
	if len(got.Outranked) != 1 || *got.Outranked[0].Rule.ID != 2 || got.Outranked[0].By != FollowByAnchor {
		t.Fatalf("outranked: %+v", got.Outranked)
	}
	if len(got.Excluded) != 1 || *got.Excluded[0].Rule.ID != 3 || got.Excluded[0].Clause != 2 ||
		got.Excluded[0].Matched[0].Fact != FactPerson {
		t.Fatalf("excluded: %+v", got.Excluded)
	}
	name := func(FollowFact, int64) string { return "Alex Sample" }
	want := "mute · domain shop.example or shop.test and source class other · unless person Alex Sample"
	if text := FollowRuleText(winner.Canonical(), name, mustTranslator(t, "en")); text != want {
		t.Fatalf("text: %q", text)
	}
	french := FollowRuleText(winner.Canonical(), nil, mustTranslator(t, "fr"))
	if !strings.Contains(french, "sauf si personne #8") {
		t.Fatalf("french text: %q", french)
	}
}
