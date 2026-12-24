// What `welcome` and a checkpoint say of the follow rules of visum#960: the converted rules to confirm or remove,
// starting rules for a base with none, and what each rule kept mute since the previous checkpoint.

package main

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// startingFollowRules are offered to a base with no rule; none is set without the owner's approval.
var startingFollowRules = []string{
	`{"when":{"unsubscribe":["link","one_click"],"known":false},"level":"mute"}`,
	`{"when":{"unsubscribe":["link","one_click"]},"level":"watch"}`,
}

func withFollowDefaults(obj *core.OrderedObject, result store.WelcomeResult, native nativeRead) {
	tr := native.rt.tr
	pending := []store.FollowLine{}
	for _, line := range result.FollowRules {
		if line.ToConfirm {
			pending = append(pending, line)
		}
	}
	if len(pending) > 0 {
		ids := make([]int64, len(pending))
		rules := make([]core.Value, len(pending))
		name, err := native.db.FollowRefNames(context.Background())
		if err != nil {
			name = nil // the rules still show, by number
		}
		for i, line := range pending {
			ids[i] = line.ID
			rules[i] = objectOf(fld("id", core.IntValue(line.ID)),
				fld("text", core.StringValue(core.FollowRuleText(line.Rule, name, tr))))
		}
		obj.Set("suivi_a_confirmer", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("message", core.StringValue(tr.T("accueil.suivi.a_confirmer"))),
			fld("regles", core.ListValue(rules)),                                            //nolint:misspell // internal key, translated at the boundary
			fld("confirmer", core.StringValue(followCommandOfIDs(tr.Prog, "confirm", ids))), //nolint:misspell // internal key, translated at the boundary
			fld("retirer", core.StringValue(followCommandOfIDs(tr.Prog, "remove", ids))),    //nolint:misspell // internal key, translated at the boundary
		))
	}
	if result.NoFollowRule {
		commands := []string{}
		for _, rule := range startingFollowRules {
			commands = append(commands, tr.Prog+" follow test --rule '"+rule+"'",
				tr.Prog+" follow set --rule '"+rule+"' --approval \"…\"")
		}
		obj.Set("suivi_a_proposer", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("message", core.StringValue(tr.T("accueil.suivi.a_proposer"))),
			fld("commandes", strListValue(commands)), //nolint:misspell // internal key, translated at the boundary
		))
	}
}

func mutedValue(muted []store.MutedByRule, native nativeRead) core.Value {
	name, err := native.db.FollowRefNames(context.Background())
	if err != nil {
		name = nil
	}
	values := make([]core.Value, len(muted))
	for i, entry := range muted {
		fields := []core.Field{fld("regle", core.IntValue(entry.RuleID))} //nolint:misspell // internal key, translated at the boundary
		if entry.Line != nil {
			fields = append(fields, fld("text", core.StringValue(core.FollowRuleText(entry.Line.Rule, name, native.rt.tr))))
		}
		values[i] = objectOf(append(fields, fld("messages", core.IntValue(int64(entry.Messages))))...)
	}
	return objectOf(
		fld("regles", core.ListValue(values)),                               //nolint:misspell // internal key, translated at the boundary
		fld("voir", core.StringValue(native.rt.tr.Prog+" to-handle --all")), //nolint:misspell // internal key, translated at the boundary
	)
}
