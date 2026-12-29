package core

import (
	"reflect"
	"strings"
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

func TestCompiledFollowRule(t *testing.T) {
	id := int64(42)
	shorthand := CompiledFollowRule(FollowRule{
		ID:       &id,
		Axis:     "sender",
		PersonID: &id,
		Level:    "mute",
	})
	if shorthand.ID == nil || *shorthand.ID != 42 {
		t.Fatalf("shorthand ID = %v, want 42", shorthand.ID)
	}
	if len(shorthand.When[FactPerson]) != 1 || shorthand.When[FactPerson][0].ID != 42 {
		t.Fatalf("shorthand When = %+v", shorthand.When)
	}
	if shorthand.Level != "mute" {
		t.Fatalf("shorthand Level = %q, want mute", shorthand.Level)
	}

	prio := int64(10)
	explicit := CompiledFollowRule(FollowRule{
		ID:       &id,
		Level:    "urgent",
		Priority: &prio,
		Conditions: &FollowConditions{
			When:   FollowCondition{FactDomain: {FollowText("example.com")}},
			Unless: []FollowCondition{{FactHasAttachments: {FollowText("true")}}},
		},
	})
	if len(explicit.When[FactDomain]) != 1 || explicit.When[FactDomain][0].Text != "example.com" {
		t.Fatalf("explicit When = %+v", explicit.When)
	}
	if len(explicit.Unless) != 1 || len(explicit.Unless[0][FactHasAttachments]) != 1 {
		t.Fatalf("explicit Unless = %+v", explicit.Unless)
	}
	if explicit.Priority == nil || *explicit.Priority != 10 {
		t.Fatalf("explicit Priority = %v, want 10", explicit.Priority)
	}
}

func TestExplainFollowRules(t *testing.T) {
	id1, id2, id3, id4 := int64(1), int64(2), int64(3), int64(4)
	person := int64(7)
	prioHigh := int64(10)
	prioLow := int64(1)
	msg := FollowMessageFeatures{
		AuthorPersonID: &person,
		AuthorMail:     "alice@example.com",
		ChannelType:    "email",
	}

	empty := ExplainFollowRules([]FollowRule{{ID: &id1, Axis: "unknown", Level: "mute"}}, msg, "digest")
	if empty.Winner != nil || empty.Level != "digest" {
		t.Fatalf("empty = %+v, want default digest and nil winner", empty)
	}

	noneMatch := ExplainFollowRules([]FollowRule{{
		ID:     &id1,
		Axis:   "domain",
		Target: "other.example",
		Level:  "mute",
	}}, msg, "normal")
	if noneMatch.Winner != nil || noneMatch.Level != "normal" {
		t.Fatalf("noneMatch = %+v, want default normal and nil winner", noneMatch)
	}

	rules := []FollowRule{
		{ID: &id4, Axis: "unknown", Level: "mute"},
		{
			ID:       &id1,
			Level:    "mute",
			Priority: &prioLow,
			Conditions: &FollowConditions{
				When: FollowCondition{FactDomain: {FollowText("example.com")}},
			},
		},
		{
			ID:       &id2,
			Level:    "now",
			Priority: &prioHigh,
			Conditions: &FollowConditions{
				When: FollowCondition{FactPerson: {FollowID(person)}},
			},
		},
		{
			ID:    &id3,
			Level: "ignore",
			Conditions: &FollowConditions{
				When:   FollowCondition{FactDomain: {FollowText("example.com")}},
				Unless: []FollowCondition{{FactPerson: {FollowID(person)}}},
			},
		},
	}

	got := ExplainFollowRules(rules, msg, "digest")
	if got.Winner == nil || got.Winner.ID == nil || *got.Winner.ID != 2 || got.Level != "now" {
		t.Fatalf("winner = %+v level=%q, want #2 now", got.Winner, got.Level)
	}
	if len(got.Outranked) != 1 || got.Outranked[0].Rule.ID == nil || *got.Outranked[0].Rule.ID != 1 || got.Outranked[0].By != "priority" {
		t.Fatalf("outranked = %+v, want #1 by priority", got.Outranked)
	}
	if len(got.Excluded) != 1 || got.Excluded[0].Rule.ID == nil || *got.Excluded[0].Rule.ID != 3 || got.Excluded[0].Clause != 1 {
		t.Fatalf("excluded = %+v, want #3 clause 1", got.Excluded)
	}
}

func TestFollowValueJSON(t *testing.T) {
	idVal := FollowValueJSON(FactPerson, FollowID(99))
	if idVal.Kind != ValueInt || idVal.Int != 99 {
		t.Errorf("FollowTypeID = %+v, want int 99", idVal)
	}

	trueVal := FollowValueJSON(FactHasAttachments, FollowText("true"))
	if trueVal.Kind != ValueBool || !trueVal.Bool {
		t.Errorf("FollowTypeBool true = %+v, want true", trueVal)
	}

	falseVal := FollowValueJSON(FactHasAttachments, FollowText("false"))
	if falseVal.Kind != ValueBool || falseVal.Bool {
		t.Errorf("FollowTypeBool false = %+v, want false", falseVal)
	}

	for _, tc := range []struct {
		fact FollowFact
		val  FollowValue
		want string
	}{
		{FactEventChange, FollowText("cancelled"), "cancelled"},
		{FactDomain, FollowText("example.com"), "example.com"},
		{FactTeam, FollowText("t1"), "t1"},
		{FactListID, FollowText("list.example.com"), "list.example.com"},
	} {
		got := FollowValueJSON(tc.fact, tc.val)
		if got.Kind != ValueString || got.Text != tc.want {
			t.Errorf("%s = %+v, want string %q", tc.fact, got, tc.want)
		}
	}
}

func TestFollowWhyText(t *testing.T) {
	en := mustTranslator(t, "en")
	fr := mustTranslator(t, "fr")
	id1, id2, id3 := int64(1), int64(2), int64(3)
	resolver := func(fact FollowFact, id int64) string {
		switch fact {
		case FactPerson:
			return "Alice"
		case FactConversation:
			return "Sprint"
		case FactTopic:
			return "Launch"
		case FactAccount:
			return "Work"
		default:
			return ""
		}
	}

	for _, tc := range []struct {
		name string
		tr   *Translator
		exp  FollowExplanation
		want []string
	}{
		{
			name: "en no rule empty level",
			tr:   en,
			exp:  FollowExplanation{},
			want: []string{en.T("msg.follow_rule.why.no_rule")},
		},
		{
			name: "en no rule with level",
			tr:   en,
			exp:  FollowExplanation{Level: "digest"},
			want: []string{"digest · " + en.T("msg.follow_rule.why.no_rule")},
		},
		{
			name: "fr no rule with level",
			tr:   fr,
			exp:  FollowExplanation{Level: "digest"},
			want: []string{"digest · " + fr.T("msg.follow_rule.why.no_rule")},
		},
		{
			name: "en numbered winner with outranked and excluded",
			tr:   en,
			exp: FollowExplanation{
				Level: "now",
				Winner: &FollowConditionRule{
					ID:   &id1,
					When: FollowCondition{FactPerson: {FollowID(1)}, FactConversation: {FollowID(2)}, FactTopic: {FollowID(3)}, FactAccount: {FollowID(4)}},
				},
				Outranked: []FollowOutranked{{
					Rule: FollowConditionRule{ID: &id2, When: FollowCondition{FactDomain: {FollowText("example.com")}}},
					By:   "priority",
				}},
				Excluded: []FollowExcluded{
					{
						Rule:   FollowConditionRule{ID: &id3, When: FollowCondition{FactDomain: {FollowText("example.com")}}, Unless: []FollowCondition{{FactHasAttachments: {FollowText("true")}}}},
						Clause: 1,
					},
					{
						Rule:   FollowConditionRule{ID: &id2, Unless: []FollowCondition{}},
						Clause: 9,
					},
				},
			},
			want: []string{"now", "#1", "Alice", "Sprint", "Launch", "Work", "#2", en.T("msg.follow_rule.why.by.priority"), "#3"},
		},
		{
			name: "fr implicit winner with outranked",
			tr:   fr,
			exp: FollowExplanation{
				Level: "mute",
				Winner: &FollowConditionRule{
					Implicit: "default-chat",
					When:     FollowCondition{FactDomain: {FollowText("example.com")}},
				},
				Outranked: []FollowOutranked{{
					Rule: FollowConditionRule{Implicit: "other-implicit"},
					By:   "anchor",
				}},
			},
			want: []string{"mute", "default-chat", "other-implicit", fr.T("msg.follow_rule.why.by.anchor")},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := FollowWhyText(tc.exp, resolver, tc.tr)
			for _, sub := range tc.want {
				if !strings.Contains(got, sub) {
					t.Errorf("FollowWhyText() = %q, missing %q", got, sub)
				}
			}
		})
	}

	for _, by := range []string{"priority", "default", "urgent", "anchor", "size", "level", "id"} {
		for _, tr := range []*Translator{en, fr} {
			got := FollowWhyText(FollowExplanation{
				Level:  "now",
				Winner: &FollowConditionRule{ID: &id1, When: FollowCondition{FactDomain: {FollowText("example.com")}}},
				Outranked: []FollowOutranked{{
					Rule: FollowConditionRule{ID: &id2},
					By:   by,
				}},
			}, nil, tr)
			if !strings.Contains(got, tr.T("msg.follow_rule.why.by."+by)) {
				t.Errorf("by=%s got=%q", by, got)
			}
		}
	}
}
