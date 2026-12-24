// Pure tests of what a key with a reach sees of the owner's rules (#910): each kind of target, then two at once.
package core

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRuleInReachByKindOfTarget(t *testing.T) {
	seen := RuleTargetSet{Discussion: []int64{1}, Person: []int64{2}, Group: []int64{3}, Topic: []int64{4},
		Account: []int64{5}, Space: []int64{6}, Case: []int64{7}, Message: []int64{8}}
	kinds := map[string]func(ids ...int64) RuleTargetSet{
		"conversation": func(ids ...int64) RuleTargetSet { return RuleTargetSet{Discussion: ids} },
		"person":       func(ids ...int64) RuleTargetSet { return RuleTargetSet{Person: ids} },
		"group":        func(ids ...int64) RuleTargetSet { return RuleTargetSet{Group: ids} },
		"topic":        func(ids ...int64) RuleTargetSet { return RuleTargetSet{Topic: ids} },
		"account":      func(ids ...int64) RuleTargetSet { return RuleTargetSet{Account: ids} },
		"space":        func(ids ...int64) RuleTargetSet { return RuleTargetSet{Space: ids} },
		"case":         func(ids ...int64) RuleTargetSet { return RuleTargetSet{Case: ids} },
		"message":      func(ids ...int64) RuleTargetSet { return RuleTargetSet{Message: ids} },
	}
	inside := map[string]int64{"conversation": 1, "person": 2, "group": 3, "topic": 4, "account": 5, "space": 6,
		"case": 7, "message": 8}
	for name, of := range kinds {
		id := inside[name]
		if kept, ok := RuleInReach(of(id, 99), seen); !ok || !reflect.DeepEqual(kept, of(id)) {
			t.Errorf("%s: one target in reach shows the rule, the other target left out: %+v %v", name, kept, ok)
		}
		if _, ok := RuleInReach(of(99), seen); ok {
			t.Errorf("%s: a target out of reach hides the rule", name)
		}
	}
}

func TestRuleInReachGeneralAndCombined(t *testing.T) {
	seen := RuleTargetSet{Account: []int64{5}, Person: []int64{2}}
	if _, ok := RuleInReach(RuleTargetSet{}, seen); !ok {
		t.Error("a rule with no target holds for every agent")
	}
	if _, ok := RuleInReach(RuleTargetSet{ConversationType: []string{"mail"}}, RuleTargetSet{}); !ok {
		t.Error("a rule aimed only at a conversation type holds for every agent")
	}
	if _, ok := RuleInReach(RuleTargetSet{ConversationType: []string{"mail"}, Account: []int64{9}}, seen); ok {
		t.Error("a conversation type does not make a rule of another account general")
	}
	if _, ok := RuleInReach(RuleTargetSet{Person: []int64{2}, Account: []int64{5}}, seen); !ok {
		t.Error("both kinds in reach")
	}
	if kept, ok := RuleInReach(RuleTargetSet{Person: []int64{2}, Account: []int64{9}}, seen); ok || len(kept.Person) > 0 {
		t.Errorf("one kind out of reach hides the whole rule: %+v %v", kept, ok)
	}
}

func TestSeenContextRulesDropsUnseenRules(t *testing.T) {
	raw := json.RawMessage(`{"a_savoir": {"regles": [{"id": 1, "texte": "kept"}, {"id": 2, "texte": "hidden"}], ` +
		`"general_rules_applied": [2, 3]}, "action": "send"}`)
	got := string(SeenContextRules(raw, func(id int64) bool { return id != 2 }))
	if strings.Contains(got, "hidden") || !strings.Contains(got, "kept") || !strings.Contains(got, "[3]") {
		t.Errorf("context cut: %s", got)
	}
	cut := json.RawMessage(`{"a_savoir": {"etat": {"a": 1}, "coupes": ["3 more rules"]}}`)
	if got := string(SeenContextRules(cut, func(int64) bool { return true })); strings.Contains(got, "more rules") ||
		!strings.Contains(got, "etat") {
		t.Errorf("the counts of the opener go: %s", got)
	}
	if string(SeenContextRules(raw, func(int64) bool { return true })) != string(raw) {
		t.Error("nothing to hide: returned as stored")
	}
	if SeenContextRules(json.RawMessage(`[`), func(int64) bool { return true }) != nil {
		t.Error("a context that cannot be read is not returned")
	}
}
