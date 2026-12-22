// The follow part of `to-handle --why` (visum#808): the rule that decided, its priority, what it matched,
// outranked and was excluded; in text mode, all of it on one line.

package main

import (
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func followMatchedValue(matched []core.FollowMatchedFact) core.Value {
	out := make([]core.Value, len(matched))
	for i, fact := range matched {
		values := make([]core.Value, len(fact.Values))
		for j, v := range fact.Values {
			values[j] = core.FollowValueJSON(fact.Fact, v)
		}
		out[i] = objectOf(fld("fact", core.StringValue(string(fact.Fact))), fld("values", core.ListValue(values)))
	}
	return core.ListValue(out)
}

// addFollowWhy adds the explanation to one entry of `--why`.
func addFollowWhy(obj *core.OrderedObject, entry store.TriageWhyEntry, name core.FollowRefName,
	tr *core.Translator, wantJSON bool) {
	why := entry.Follow
	why.Level = entry.Level
	if !wantJSON {
		obj.Set("explanation", core.StringValue(core.FollowWhyText(why, name, tr)))
		return
	}
	ruleText := func(rule core.FollowConditionRule) core.Value {
		return core.StringValue(core.FollowRuleText(rule, name, tr))
	}
	if why.Winner != nil {
		obj.Set("text", ruleText(*why.Winner))
		obj.Set("priority", ptrIntValue(why.Winner.Priority))
		obj.Set("matched", followMatchedValue(why.Matched))
	}
	outranked := make([]core.Value, len(why.Outranked))
	for i, o := range why.Outranked {
		outranked[i] = objectOf(fld("id", ptrIntValue(o.Rule.ID)), fld("text", ruleText(o.Rule)),
			fld("by", core.StringValue(o.By)))
	}
	excluded := make([]core.Value, len(why.Excluded))
	for i, e := range why.Excluded {
		excluded[i] = objectOf(fld("id", ptrIntValue(e.Rule.ID)), fld("text", ruleText(e.Rule)),
			fld("clause", core.IntValue(int64(e.Clause))), fld("matched", followMatchedValue(e.Matched)))
	}
	obj.Set("outranked", core.ListValue(outranked))
	obj.Set("excluded", core.ListValue(excluded))
}
