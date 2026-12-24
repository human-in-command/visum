package core

import (
	"strconv"
	"strings"
)

func CompiledFollowRule(rule FollowRule) FollowConditionRule { return followCompiled(rule) }

func ExplainFollowRules(rules []FollowRule, m FollowMessageFeatures, defaultLevel string) FollowExplanation {
	compiled := []FollowConditionRule{}
	for _, rule := range rules {
		if c := followCompiled(rule); len(c.When) > 0 {
			compiled = append(compiled, c)
		}
	}
	return ResolveFollowConditions(compiled, FollowFactsOf(m), defaultLevel)
}

func FollowValueJSON(fact FollowFact, v FollowValue) Value {
	spec, _, _ := followSpecOf(fact)
	switch spec.kind {
	case FollowTypeID:
		return IntValue(v.ID)
	case FollowTypeBool:
		return BoolValue(v.Text == "true")
	case FollowTypeEnum, FollowTypeDomain, FollowTypeTeam, FollowTypeListID:
	}
	return StringValue(followPublicValue(fact, v))
}

func followRuleNumber(rule FollowConditionRule) string {
	if rule.ID == nil {
		return rule.Implicit
	}
	return "#" + strconv.FormatInt(*rule.ID, 10)
}

func FollowWhyText(e FollowExplanation, name FollowRefName, tr *Translator) string {
	parts := []string{}
	if e.Level != "" {
		parts = append(parts, e.Level)
	}
	if e.Winner == nil {
		parts = append(parts, tr.T("msg.follow_rule.why.no_rule"))
	} else {
		outranks := ""
		if len(e.Outranked) > 0 {
			next := e.Outranked[0]
			outranks = tr.T("msg.follow_rule.why.outranks", StringParam("rule", followRuleNumber(next.Rule)),
				StringParam("criterion", tr.T("msg.follow_rule.why.by."+next.By)))
		}
		parts = append(parts, tr.T("msg.follow_rule.why.rule",
			StringParam("rule", followRuleNumber(*e.Winner)),
			StringParam("condition", followConditionText(e.Winner.When, name, tr)),
			IntParam("n", int64(len(e.Winner.When))), StringParam("outranks", outranks)))
	}
	for _, excluded := range e.Excluded {
		clause := FollowCondition{}
		if i := excluded.Clause - 1; i >= 0 && i < len(excluded.Rule.Unless) {
			clause = excluded.Rule.Unless[i]
		}
		parts = append(parts, tr.T("msg.follow_rule.why.skipped",
			StringParam("rule", followRuleNumber(excluded.Rule)),
			StringParam("condition", followConditionText(clause, name, tr))))
	}
	return strings.Join(parts, " · ")
}

func FollowPriorityOf(text string, tr *Translator) (*int64, error) {
	text = strings.TrimSpace(text)
	if strings.EqualFold(text, "none") {
		return nil, nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return nil, followRuleError(tr, "bad_priority")
	}
	return &n, nil
}
