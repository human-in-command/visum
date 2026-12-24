// What a client key with a reach sees of the owner's rules (#910). A rule is seen when every kind of target it names
// is within the reach; a conversation type alone restricts nothing. The targets the reach does not show are dropped
// from a seen rule, which never leaves a kind empty, so a restricted rule never reads as a general one. Pure.

//nolint:misspell // the stored keys of the rendered context are French, shared with Python
package core

import (
	"encoding/json"
	"slices"
)

// RuleInReach says whether a rule with these targets is seen by a reach that shows `seen`, and the targets it shows.
func RuleInReach(targets, seen RuleTargetSet) (RuleTargetSet, bool) {
	ok := true
	keep := func(named, shown []int64) []int64 {
		var out []int64
		for _, id := range named {
			if slices.Contains(shown, id) {
				out = append(out, id)
			}
		}
		if len(named) > 0 && len(out) == 0 {
			ok = false
		}
		return out
	}
	kept := RuleTargetSet{
		Discussion:       keep(targets.Discussion, seen.Discussion),
		Person:           keep(targets.Person, seen.Person),
		Group:            keep(targets.Group, seen.Group),
		Topic:            keep(targets.Topic, seen.Topic),
		ConversationType: targets.ConversationType,
		Account:          keep(targets.Account, seen.Account),
		Space:            keep(targets.Space, seen.Space),
		Case:             keep(targets.Case, seen.Case),
		Message:          keep(targets.Message, seen.Message),
	}
	if !ok {
		return RuleTargetSet{}, false
	}
	return kept, true
}

// SeenContextRules cuts the stored context of a pre-flight to the rules the caller sees: the lines of its rule list
// and the numbers of the general rules applied. Its cut lines go too: they count the rules of whoever opened it. A
// context with nothing to hide is returned as stored, and one that cannot be read is not returned.
func SeenContextRules(raw json.RawMessage, sees func(int64) bool) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	value, err := decodeValue(raw)
	if err != nil || value.Kind != ValueObject {
		return nil
	}
	block, present := value.Object.Get("a_savoir")
	if !present || block.Kind != ValueObject {
		return raw
	}
	hidden := false
	if _, counted := block.Object.Get("coupes"); counted {
		block.Object, hidden = withoutKey(block.Object, "coupes"), true
	}
	for _, key := range []string{"regles", "general_rules_applied"} {
		list, ok := block.Object.Get(key)
		if !ok || list.Kind != ValueList {
			continue
		}
		kept := []Value{}
		for _, item := range list.List {
			number := item
			if item.Kind == ValueObject {
				number, _ = item.Object.Get("id")
			}
			if number.Kind == ValueInt && sees(number.Int) {
				kept = append(kept, item)
			}
		}
		if len(kept) != len(list.List) {
			hidden = true
			block.Object.Set(key, ListValue(kept))
		}
	}
	if !hidden {
		return raw
	}
	value.Object.Set("a_savoir", block)
	out, err := PythonJSON(value)
	if err != nil {
		return nil
	}
	return json.RawMessage(out)
}

// withoutKey is the object with every field but one.
func withoutKey(object OrderedObject, key string) OrderedObject {
	kept := NewOrderedObject()
	for _, field := range object.Fields() {
		if field.Key != key {
			kept.Set(field.Key, field.Value)
		}
	}
	return kept
}
