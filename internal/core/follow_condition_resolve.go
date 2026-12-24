// Which condition rule wins on a message, why, and how a rule reads in one line (visum#805). The order
// is: an explicit priority (higher first), `urgent`, the best anchor rank, more facts in `when`, the
// most attentive level, the lowest id. Pure: rules and facts are values handed in by the caller.

package core

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// The criteria that rank one rule before another.
const (
	FollowByDefault  = "default"
	FollowByPriority = "priority"
	FollowByUrgent   = "urgent"
	FollowByAnchor   = "anchor"
	FollowBySize     = "size"
	FollowByLevel    = "level"
	FollowByID       = "id"
)

// followAnchorRank is the best anchor rank among the facts of a condition.
func followAnchorRank(c FollowCondition) int {
	rank := followRankQualifier
	for fact := range c {
		if spec, _, ok := followSpecOf(fact); ok {
			rank = min(rank, spec.rank)
		}
	}
	return rank
}

// compareFollowPriority puts a rule with a priority first, the higher before the lower.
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

// followCompare orders two rules (negative: a first) and names the criterion that decided, "" when
// nothing separates them.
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

// SortFollowConditionRules puts rules in their effective order, the order a resolution reads them.
func SortFollowConditionRules(rules []FollowConditionRule) {
	slices.SortStableFunc(rules, func(a, b FollowConditionRule) int {
		order, _ := followCompare(a, b)
		return order
	})
}

// FollowMatchedFact is one fact of a condition that held, with the message's values that held it.
type FollowMatchedFact struct {
	Fact   FollowFact
	Values []FollowValue
}

// FollowOutranked is a matching rule the winner beat, and the criterion that decided.
type FollowOutranked struct {
	Rule FollowConditionRule
	By   string
}

// FollowExcluded is a rule whose `when` held but an `unless` held too: the clause (from 1, in the
// rule's order) and what it matched.
type FollowExcluded struct {
	Rule    FollowConditionRule
	Clause  int
	Matched []FollowMatchedFact
}

// FollowExplanation is a resolution and why: the level, the winning rule (nil: the default level), what
// it matched, what it outranked and what an `unless` excluded.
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

// ResolveFollowConditions answers the level of a message among condition rules. A rule matches when its
// `when` holds and no `unless` holds; with none, the default level.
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

// FollowRefName names the row of a row-id fact; an empty answer shows the id.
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
