// The stored form of a condition rule (visum#806): one row per fact value, the columns a rule keeps on
// its own line so that today's readers still work, and a loaded rule read back from its rows. Pure:
// the SQL lives in the store.

package core

import (
	"slices"
	"strconv"
)

// FollowConditions are the clauses of a loaded rule.
type FollowConditions struct {
	When   FollowCondition
	Unless []FollowCondition
}

// hold says whether `when` holds and no `unless` does.
func (c FollowConditions) hold(facts FollowFacts) bool {
	return c.When.Holds(facts) &&
		!slices.ContainsFunc(c.Unless, func(clause FollowCondition) bool { return clause.Holds(facts) })
}

// followCompiled is a stored rule as a condition rule. Without condition rows its one axis is read.
func followCompiled(rule FollowRule) FollowConditionRule {
	if rule.Conditions == nil {
		converted, _ := FollowConditionRuleOf(rule)
		converted.Priority = rule.Priority
		return converted
	}
	return FollowConditionRule{
		ID: rule.ID, When: rule.Conditions.When, Unless: rule.Conditions.Unless, Level: rule.Level,
		Priority: rule.Priority, Implicit: rule.Implicit, Default: rule.IsDefault(),
	}
}

// FollowTargetKey is what a stored rule is about, comparable with FollowConditionRule.TargetKey; false
// for a rule that says nothing.
func FollowTargetKey(rule FollowRule) (string, bool) {
	compiled := followCompiled(rule)
	if len(compiled.When) == 0 {
		return "", false
	}
	return compiled.TargetKey(), true
}

// FollowConditionRow is one stored value: clause 0 is `when`, n the n-th `unless`. ID is set for a
// row-id fact, Text for the others.
type FollowConditionRow struct {
	Clause int64
	Fact   FollowFact
	Text   string
	ID     *int64
}

// FollowConditionRows are the rows of a rule, in canonical order.
func FollowConditionRows(rule FollowConditionRule) []FollowConditionRow {
	canonical := rule.Canonical()
	rows := []FollowConditionRow{}
	for clause, condition := range append([]FollowCondition{canonical.When}, canonical.Unless...) {
		for _, fact := range condition.facts() {
			spec, _, _ := followSpecOf(fact)
			for _, v := range condition[fact] {
				row := FollowConditionRow{Clause: int64(clause), Fact: fact, Text: v.Text}
				if spec.kind == FollowTypeID {
					id := v.ID
					row.ID = &id
				}
				rows = append(rows, row)
			}
		}
	}
	return rows
}

// FollowConditionsOfRows reads the rows of one rule back, nil without any. A fact this version does not
// know (a `keyword` row of before) stays in its clause, which then never holds.
func FollowConditionsOfRows(rows []FollowConditionRow) *FollowConditions {
	if len(rows) == 0 {
		return nil
	}
	clauses := map[int64]FollowCondition{0: {}}
	numbers := []int64{}
	for _, row := range rows {
		if clauses[row.Clause] == nil {
			clauses[row.Clause] = FollowCondition{}
		}
		if row.Clause > 0 && !slices.Contains(numbers, row.Clause) {
			numbers = append(numbers, row.Clause)
		}
		value := FollowValue{Text: row.Text}
		if row.ID != nil {
			value = FollowID(*row.ID)
		}
		clauses[row.Clause][row.Fact] = append(clauses[row.Clause][row.Fact], value)
	}
	slices.Sort(numbers)
	out := &FollowConditions{When: clauses[0]}
	for _, number := range numbers {
		out.Unless = append(out.Unless, clauses[number])
	}
	return out
}

// followQualifierAxis is the stored axis of a rule made of qualifiers only.
const followQualifierAxis = "qualifier"

// followAxisNames are the stored axis names that differ from their anchor fact: the ones of the one-axis
// rules, which stored rows and `follow list` keep.
var followAxisNames = map[FollowFact]string{
	FactPerson: "sender", FactChannelType: "source_type", FactChannelKind: "source_type",
	FactSourceClass: "source_type",
}

// followAnchorFact is the most specific fact of a condition, "" when it holds qualifiers only.
func followAnchorFact(c FollowCondition) FollowFact {
	best, anchor := followRankQualifier, FollowFact("")
	for _, fact := range c.facts() {
		// A class ranks with a channel type but is no anchor: it names a row's axis only when alone.
		if spec, _, ok := followSpecOf(fact); ok && fact != FactSourceClass && spec.rank < best {
			best, anchor = spec.rank, fact
		}
	}
	return anchor
}

// FollowRuleColumns are the columns a rule keeps on its own line: its axis, and the one value of its
// anchor when it has one. A one-fact rule reads as the one-axis rule it is.
func FollowRuleColumns(rule FollowConditionRule) FollowTarget {
	anchor := followAnchorFact(rule.When)
	if anchor == "" && len(rule.When) == 1 && len(rule.Unless) == 0 && rule.When[FactSourceClass] != nil {
		anchor = FactSourceClass
	}
	out := FollowTarget{Axis: string(anchor)}
	if anchor == "" {
		out.Axis = followQualifierAxis
		return out
	}
	if name, ok := followAxisNames[anchor]; ok {
		out.Axis = name
	}
	values := rule.Canonical().When[anchor]
	if anchor == FactEventChange && len(values) == 2 {
		values = []FollowValue{FollowText("any")}
	}
	if len(values) != 1 {
		return out
	}
	spec, _, _ := followSpecOf(anchor)
	if spec.kind != FollowTypeID {
		text := values[0].Text
		out.Target = &text
		return out
	}
	id := values[0].ID
	switch anchor { //nolint:exhaustive // only these anchors have their own column; any other keeps its id as text
	case FactPerson:
		out.PersonID = &id
	case FactConversation:
		out.ConversationID = &id
	case FactTopic:
		out.TopicID = &id
	case FactAccount:
		out.AccountID = &id
	default:
		text := strconv.FormatInt(id, 10)
		out.Target = &text
	}
	return out
}
