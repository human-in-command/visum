package core

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

const (
	FollowByDefault  = "default"
	FollowByPriority = "priority"
	FollowByUrgent   = "urgent"
	FollowByAnchor   = "anchor"
	FollowBySize     = "size"
	FollowByLevel    = "level"
	FollowByID       = "id"
)

func followAnchorRank(c FollowCondition) int {
	rank := followRankQualifier
	for fact := range c {
		if spec, _, ok := followSpecOf(fact); ok {
			rank = min(rank, spec.rank)
		}
	}
	return rank
}

func compareFollowPriority(a, b *int64) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	default:
		return cmp.Compare(*b, *a)
	}
}

// Orders two rules (negative: a first) and names the criterion that decided; "" when nothing separates them.
func followCompare(a, b FollowConditionRule) (int, string) {
	urgent := func(r FollowConditionRule) int {
		if r.Level == "urgent" {
			return 0
		}
		return 1
	}
	converted := func(r FollowConditionRule) int {
		if r.Default {
			return 1
		}
		return 0
	}
	id := func(r FollowConditionRule) int64 {
		if r.ID == nil {
			return 0
		}
		return *r.ID
	}
	steps := []struct {
		order int
		by    string
	}{
		{cmp.Compare(converted(a), converted(b)), FollowByDefault},
		{compareFollowPriority(a.Priority, b.Priority), FollowByPriority},
		{cmp.Compare(urgent(a), urgent(b)), FollowByUrgent},
		{cmp.Compare(followAnchorRank(a.When), followAnchorRank(b.When)), FollowByAnchor},
		{cmp.Compare(len(b.When), len(a.When)), FollowBySize},
		{cmp.Compare(followLevelRank(a.Level), followLevelRank(b.Level)), FollowByLevel},
		{cmp.Compare(id(a), id(b)), FollowByID},
	}
	for _, step := range steps {
		if step.order != 0 {
			return step.order, step.by
		}
	}
	return 0, ""
}

func SortFollowConditionRules(rules []FollowConditionRule) {
	slices.SortStableFunc(rules, func(a, b FollowConditionRule) int {
		order, _ := followCompare(a, b)
		return order
	})
}

type FollowMatchedFact struct {
	Fact   FollowFact
	Values []FollowValue
}

type FollowOutranked struct {
	Rule FollowConditionRule
	By   string
}

// The unless that matched, counted from 1 in the rule's order, with what it matched.
type FollowExcluded struct {
	Rule    FollowConditionRule
	Clause  int
	Matched []FollowMatchedFact
}

type FollowExplanation struct {
	Level     string
	Winner    *FollowConditionRule
	Matched   []FollowMatchedFact
	Outranked []FollowOutranked
	Excluded  []FollowExcluded
}

func followMatched(c FollowCondition, facts FollowFacts) []FollowMatchedFact {
	matched := []FollowMatchedFact{}
	for _, fact := range c.facts() {
		values := []FollowValue{}
		for _, v := range facts[fact] {
			if slices.Contains(c[fact], v) {
				values = append(values, v)
			}
		}
		matched = append(matched, FollowMatchedFact{Fact: fact, Values: values})
	}
	return matched
}

func ResolveFollowConditions(rules []FollowConditionRule, facts FollowFacts, defaultLevel string) FollowExplanation {
	out := FollowExplanation{Level: defaultLevel}
	matching := []FollowConditionRule{}
	for _, rule := range rules {
		if !rule.When.Holds(facts) {
			continue
		}
		clause := slices.IndexFunc(rule.Unless, func(c FollowCondition) bool { return c.Holds(facts) })
		if clause < 0 {
			matching = append(matching, rule)
			continue
		}
		out.Excluded = append(out.Excluded, FollowExcluded{
			Rule: rule, Clause: clause + 1, Matched: followMatched(rule.Unless[clause], facts),
		})
	}
	if len(matching) == 0 {
		return out
	}
	SortFollowConditionRules(matching)
	winner := matching[0]
	out.Level, out.Winner, out.Matched = winner.Level, &winner, followMatched(winner.When, facts)
	for _, rule := range matching[1:] {
		_, by := followCompare(winner, rule)
		if by == "" {
			by = FollowByID
		}
		out.Outranked = append(out.Outranked, FollowOutranked{Rule: rule, By: by})
	}
	return out
}

// Names the row of a row-id fact; "" shows the id instead.
type FollowRefName func(fact FollowFact, id int64) string

// FollowRuleText is a rule on one line: `level · when · unless clause · priority N`. name may be nil.
func FollowRuleText(rule FollowConditionRule, name FollowRefName, tr *Translator) string {
	parts := []string{rule.Level, followConditionText(rule.When, name, tr)}
	for _, clause := range rule.Unless {
		parts = append(parts, tr.T("msg.follow_rule.text.unless",
			StringParam("condition", followConditionText(clause, name, tr))))
	}
	if rule.Priority != nil {
		parts = append(parts, tr.T("msg.follow_rule.text.priority",
			StringParam("priority", strconv.FormatInt(*rule.Priority, 10))))
	}
	return strings.Join(parts, " · ")
}

func followConditionText(c FollowCondition, name FollowRefName, tr *Translator) string {
	terms := []string{}
	for _, fact := range c.facts() {
		values := []string{}
		for _, v := range c[fact] {
			values = append(values, followValueText(fact, v, name, tr))
		}
		terms = append(terms, tr.T("msg.follow_rule.fact."+string(fact))+" "+
			strings.Join(values, " "+tr.T("msg.follow_rule.text.or")+" "))
	}
	return strings.Join(terms, " "+tr.T("msg.follow_rule.text.and")+" ")
}

func followValueText(fact FollowFact, v FollowValue, name FollowRefName, tr *Translator) string {
	spec, _, _ := followSpecOf(fact)
	if spec.kind == FollowTypeBool {
		return tr.T("msg.follow_rule.text." + v.Text)
	}
	if spec.kind == FollowTypeID && name != nil {
		if found := name(fact, v.ID); found != "" {
			return found
		}
	}
	return followPublicValue(fact, v)
}
