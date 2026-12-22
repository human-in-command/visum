// The explanation line and the equivalence of the shorthand flags with a JSON rule (visum#808). Pure.

package core

import (
	"reflect"
	"testing"
)

func TestFollowShorthandKeepsItsColumns(t *testing.T) {
	id := int64(7)
	for _, rule := range []FollowRule{
		{Axis: "sender", PersonID: &id}, {Axis: "conversation", ConversationID: &id}, {Axis: "topic", TopicID: &id},
		{Axis: "account", AccountID: &id}, {Axis: "domain", Target: "shop.example"}, {Axis: "team", Target: "t1"},
		{Axis: "source_type", Target: "chat_1a1"}, {Axis: "source_type", Target: SourceClassOther},
		{Axis: "event_change", Target: "any"}, {Axis: "event_change", Target: "cancelled"},
	} {
		rule.Level = "mute"
		compiled, ok := FollowConditionRuleOf(rule)
		if !ok {
			t.Fatalf("%+v: no condition", rule)
		}
		got := followRuleOfColumns(FollowRuleColumns(compiled.Canonical()), rule.Level)
		if !reflect.DeepEqual(got, rule) {
			t.Errorf("%s %s: got %+v want %+v", rule.Axis, rule.Target, got, rule)
		}
	}
}

func followRuleOfColumns(c FollowTarget, level string) FollowRule {
	rule := FollowRule{
		Axis: c.Axis, PersonID: c.PersonID, ConversationID: c.ConversationID, TopicID: c.TopicID,
		AccountID: c.AccountID, Level: level,
	}
	if c.Target != nil {
		rule.Target = *c.Target
	}
	return rule
}

func TestFollowPriorityOf(t *testing.T) {
	tr := testTranslator(t)
	if p, err := FollowPriorityOf("none", tr); err != nil || p != nil {
		t.Errorf("none: %v %v", p, err)
	}
	if p, err := FollowPriorityOf(" 5 ", tr); err != nil || p == nil || *p != 5 {
		t.Errorf("5: %v %v", p, err)
	}
	if _, err := FollowPriorityOf("high", tr); err == nil {
		t.Error("high is accepted")
	}
}
