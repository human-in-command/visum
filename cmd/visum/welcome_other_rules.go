package main

import (
	"context"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// The rules are read through `rule list`, so a key with a reach counts only those it may read,
// and gets the warning of `rule list` whether or not a rule was left out.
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
	if n, moments := countOtherRules(listed.Rules, shown); n > 0 && data.Kind == core.ValueObject {
		data.Object.Set("autres_regles", core.StringValue(native.rt.tr.T("accueil.autres_regles", //nolint:misspell // internal keys
			core.IntParam("n", int64(n)), core.StringParam("moments", strings.Join(moments, ", ")),
			core.StringParam("prog", native.rt.tr.Prog))))
	}
	return data
}

func rulesFirst(data core.Value) core.Value {
	if data.Kind != core.ValueObject {
		return data
	}
	head := []string{"titulaire", "autres_regles", "regles", "regles_a_trier"} //nolint:misspell // internal keys
	ordered := core.NewOrderedObject()
	for _, key := range head {
		if value, present := data.Object.Get(key); present {
			ordered.Set(key, value)
		}
	}
	for _, field := range data.Object.Fields() {
		if !slices.Contains(head, field.Key) {
			ordered.Set(field.Key, field.Value)
		}
	}
	return core.ObjectValue(ordered)
}

func countOtherRules(listed, shown []store.RuleLine) (int, []string) {
	seen := map[int64]bool{}
	for _, rule := range shown {
		seen[rule.ID] = true
	}
	n, held := 0, map[string]bool{}
	for _, rule := range listed {
		if seen[rule.ID] {
			continue
		}
		n++
		for _, moment := range rule.Moments {
			held[moment] = true
		}
		if len(rule.Moments) == 0 {
			held["to_sort"] = true
		}
	}
	order := append(slices.Clone(core.RuleMoments), "to_sort")
	return n, slices.DeleteFunc(order, func(moment string) bool { return !held[moment] })
}
