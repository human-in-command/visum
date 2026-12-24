// The rules `welcome` does not list (#938): those attached to a person, a topic, a conversation, an account or a
// space apply only there, so the answer says how many there are and the command that lists them.
package main

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// withOtherRules lays that count on the answer. It reads the rules through `rule list`, so a key with a reach counts
// only those it may read, and gets the warning of `rule list`, said whether or not a rule was left out.
func withOtherRules(data core.Value, native nativeRead, shown []store.RuleLine, warnings *[]string) core.Value {
	if native.db.Reach() != nil {
		*warnings = append(*warnings, native.rt.tr.T("msg.services_rule.reach_cut")) //nolint:misspell // internal message key
	}
	all := 0
	listed, err := native.db.RuleList(context.Background(), store.RuleListOptions{
		NowISO: nowISO(native), Limit: &all, Location: native.rt.loc, Translator: native.rt.tr,
	})
	if err != nil {
		*warnings = append(*warnings, err.Error())
		return data
	}
	if n := countOtherRules(listed.Rules, shown); n > 0 && data.Kind == core.ValueObject {
		data.Object.Set("autres_regles", core.StringValue(native.rt.tr.T("accueil.autres_regles", //nolint:misspell // internal keys
			core.IntParam("n", int64(n)), core.StringParam("prog", native.rt.tr.Prog))))
	}
	return data
}

// countOtherRules counts the rules with a target that are listed and not already shown. Pure.
func countOtherRules(listed, shown []store.RuleLine) int {
	seen := map[int64]bool{}
	for _, rule := range shown {
		seen[rule.ID] = true
	}
	n := 0
	for _, rule := range listed {
		if len(rule.Targets) > 0 && !seen[rule.ID] {
			n++
		}
	}
	return n
}
