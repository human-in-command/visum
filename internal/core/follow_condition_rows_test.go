// The stored form of condition rules (visum#806): the mapping of one-axis rows, the round trip through
// rows and columns, and a kept `keyword` row that never matches.
package core

import (
	"reflect"
	"testing"
)

// The migration mapping: sender becomes person, each source_type value its fact.
func TestFollowAxisMigrationMapping(t *testing.T) {
	facts := map[string]FollowFact{
		"conversation_mail": FactChannelType, "chat_1a1": FactChannelType, "chat_groupe": FactChannelType,
		"canal_equipe": FactChannelType, "agenda": FactChannelType, "other": FactSourceClass,
		"primary": FactSourceClass, "instant_messaging": FactChannelKind, "mailbox": FactChannelKind,
		"social_network": FactChannelKind, "calendar": FactChannelKind,
	}
	if len(facts) != len(FollowSourceTypes) {
		t.Fatalf("every source type is pinned: %d of %d", len(facts), len(FollowSourceTypes))
	}
	rules := map[FollowFact]FollowRule{
		FactPerson: {Axis: "sender", PersonID: followPtr(3)}, FactConversation: {Axis: "conversation", ConversationID: followPtr(5)},
		FactTopic: {Axis: "topic", TopicID: followPtr(7)}, FactAccount: {Axis: "account", AccountID: followPtr(9)},
		FactDomain: {Axis: "domain", Target: "fixture.example"}, FactTeam: {Axis: "team", Target: "team-a"},
		FactEventChange: {Axis: "event_change", Target: "any"},
	}
	for value, fact := range facts {
		rules[fact] = FollowRule{Axis: "source_type", Target: value}
		assertRoundTrip(t, fact, rules[fact])
	}
	for fact, rule := range rules {
		assertRoundTrip(t, fact, rule)
	}
}

// assertRoundTrip maps a one-axis rule to rows, reads them back, and expects the same columns.
func assertRoundTrip(t *testing.T, fact FollowFact, rule FollowRule) {
	t.Helper()
	converted, ok := FollowConditionRuleOf(rule)
	if !ok {
		t.Fatalf("%+v maps to nothing", rule)
	}
	rows := FollowConditionRows(converted)
	if len(rows) == 0 || rows[0].Clause != 0 || rows[0].Fact != fact {
		t.Fatalf("%+v: rows %+v, want fact %s", rule, rows, fact)
	}
	back := FollowConditionsOfRows(rows)
	if !reflect.DeepEqual(back.When, converted.Canonical().When) || back.Unless != nil {
		t.Fatalf("%+v: read back %+v", rule, back)
	}
	columns := FollowRuleColumns(converted)
	target := ""
	if columns.Target != nil {
		target = *columns.Target
	}
	if columns.Axis != rule.Axis || target != rule.Target || !reflect.DeepEqual(columns.PersonID, rule.PersonID) ||
		!reflect.DeepEqual(columns.ConversationID, rule.ConversationID) ||
		!reflect.DeepEqual(columns.TopicID, rule.TopicID) || !reflect.DeepEqual(columns.AccountID, rule.AccountID) {
		t.Fatalf("%+v: columns %+v", rule, columns)
	}
}

func TestFollowStoredCompoundRule(t *testing.T) {
	rule := FollowConditionRule{
		When:   FollowCondition{FactKnown: {FollowBool(true)}, FactGroup: {FollowID(4)}},
		Unless: []FollowCondition{{FactPerson: {FollowID(8)}}, {FactDomain: {FollowText("fixture.example")}}},
	}
	back := FollowConditionsOfRows(FollowConditionRows(rule))
	canonical := rule.Canonical()
	if !reflect.DeepEqual(back.When, canonical.When) || !reflect.DeepEqual(back.Unless, canonical.Unless) {
		t.Fatalf("round trip: %+v", back)
	}
	if columns := FollowRuleColumns(rule); columns.Axis != "group" || columns.Target == nil || *columns.Target != "4" {
		t.Fatalf("anchor column: %+v", columns)
	}
	qualifiers := FollowConditionRule{When: FollowCondition{FactKnown: {FollowBool(true)}}}
	if columns := FollowRuleColumns(qualifiers); columns.Axis != "qualifier" || columns.Target != nil {
		t.Fatalf("qualifiers only: %+v", columns)
	}
}

// A `keyword` row is kept and never matches, not even when urgent.
func TestFollowKeywordRowNeverMatches(t *testing.T) {
	keyword := FollowRule{ID: followPtr(1), Axis: "keyword", Target: "fixture", Level: "urgent",
		Conditions: FollowConditionsOfRows([]FollowConditionRow{{Fact: "keyword", Text: "fixture"}})}
	features := FollowMessageFeatures{AuthorPersonID: followPtr(3), AuthorMail: "a@fixture.example", ChannelType: "chat_1a1"}
	if got := ResolveFollowRule([]FollowRule{keyword}, features, "follow"); got.Rule != nil || got.Level != "follow" {
		t.Fatalf("a keyword row matched: %+v", got)
	}
}

func TestFollowStoredPriorityAndUnless(t *testing.T) {
	features := FollowMessageFeatures{AuthorPersonID: followPtr(3), ChannelID: followPtr(5)}
	person := FollowRule{ID: followPtr(1), Axis: "sender", PersonID: followPtr(3), Level: "urgent"}
	ranked := FollowRule{ID: followPtr(2), Level: "mute", Priority: followPtr(1),
		Conditions: &FollowConditions{When: FollowCondition{FactConversation: {FollowID(5)}}}}
	if got := ResolveFollowRule([]FollowRule{person, ranked}, features, "follow"); *got.Rule.ID != 2 {
		t.Fatalf("a priority outranks urgent: %+v", got.Rule)
	}
	ranked.Conditions.Unless = []FollowCondition{{FactPerson: {FollowID(3)}}}
	if got := ResolveFollowRule([]FollowRule{person, ranked}, features, "follow"); *got.Rule.ID != 1 {
		t.Fatalf("an unless excludes: %+v", got.Rule)
	}
}
