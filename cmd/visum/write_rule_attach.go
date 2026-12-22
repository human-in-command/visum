// The native `rule attach` (ported from `cmd_rattacher` of `assistant/services_rule.py`): when a rule matters and
// what it concerns. The merge and the guardrails are the core's, the SQL the store's; this file reads the options,
// resolves the targets, asks the owner's approval only where Python does (changing the end of a rule the owner
// stated), and formats the response.

package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// ruleTargetOptions are the seven target filter options shared by `rule add`, `rule list` and `rule attach`.
// keys is the help key prefix of the command that takes them.
func ruleTargetOptions(keys string) []optDecl {
	return []optDecl{
		{flag: "--person", dest: "personne", kind: optAppendText, help: keys + ".personne"},                                                             //nolint:misspell // internal dest name
		{flag: "--group", dest: "groupe", kind: optAppendText, help: keys + ".groupe"},                                                                  //nolint:misspell // internal dest name
		{flag: "--topic", dest: "sujet", kind: optAppendText, help: keys + ".sujet"},                                                                    //nolint:misspell // internal dest name
		{flag: "--conversation", dest: "discussion", kind: optAppendText, help: keys + ".discussion"},                                                   //nolint:misspell // internal dest name
		{flag: "--conversation-type", dest: "type_discussion", kind: optAppendChoice, choices: core.StyleChannelTypes, help: keys + ".type-discussion"}, //nolint:misspell // internal dest name
		{flag: "--account", dest: "compte", kind: optAppendText, help: keys + ".compte"},                                                                //nolint:misspell // internal dest name
		{flag: "--space", dest: "espace", kind: optAppendText, help: keys + ".espace"},                                                                  //nolint:misspell // internal dest name
	}
}

// ruleAttachDecl is the native `rule attach <id> [--moment ...] [targets] [--until ...] [--rank N] [--clear ...]`.
func ruleAttachDecl() verbDecl {
	options := []optDecl{{flag: "--moment", dest: "moment", kind: optAppendChoice, choices: core.RuleMoments, help: "arg.rule rattacher.moment"}}
	options = append(options, ruleTargetOptions("arg.rule rattacher")...)
	options = append(options,
		optDecl{flag: "--until", dest: "jusqu_a", kind: optText, help: "arg.rule rattacher.jusqu-a"},                                     //nolint:misspell // internal dest name
		optDecl{flag: "--rank", dest: "rang", kind: optInt, help: "arg.rule rattacher.rang"},                                             //nolint:misspell // internal dest name
		optDecl{flag: "--clear", dest: "vider", kind: optAppendChoice, choices: core.RuleClearChoices, help: "arg.rule rattacher.vider"}, //nolint:misspell // internal dest name
		approvalOptionAs(false, "arg.rule rattacher.parole"),
	)
	return verbDecl{
		internal: "rule rattacher", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.rule attach.id"}},
			options:     options,
		},
		native: ruleAttachVerb,
	}
}

// ruleAttachPlan reads the options into the settled plan and merged axes: the refusal is already written when
// the second answer is false.
func ruleAttachPlan(native nativeRead, v *leafValues, internal string, view store.RuleAttachView, wantJSON bool,
	stdout, stderr io.Writer) (core.RuleAttachPlan, []core.RuleAxis, int, bool) {
	cleared := map[string]bool{}
	clearEnd, clearRank := false, false
	for _, flag := range v.all("vider") { //nolint:misspell // internal dest name
		switch axis := core.RuleClearable[flag]; axis {
		case "fin_le": //nolint:misspell // stored column name, shared with Python
			clearEnd = true
		case "rang": //nolint:misspell // stored column name, shared with Python
			clearRank = true
		default:
			cleared[axis] = true
		}
	}
	targets, refusal, err := resolveRuleTargets(native, v)
	if refusal != nil {
		return core.RuleAttachPlan{}, nil, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), false
	}
	if err != nil {
		return core.RuleAttachPlan{}, nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	axes := core.MergeRuleAxes(view.Axes, cleared, core.RuleAxesInOrder(targets, core.RuleAttachAxisOrder))
	plan, err := core.PlanRuleAttach(core.RuleAttachInput{
		Rule: view.Rule, Moments: v.all("moment"), EndText: textOptPtr(v, "jusqu_a"), ClearEnd: clearEnd, //nolint:misspell // internal dest name
		Rank: int64OptPtr(v, "rang"), ClearRank: clearRank, Now: nowISO(native), Loc: native.rt.loc, //nolint:misspell // internal dest name
	}, native.rt.tr)
	if err != nil {
		return core.RuleAttachPlan{}, nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), false
	}
	return plan, axes, 0, true
}

// ruleAttachVerb answers `rule attach`.
func ruleAttachVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	id := v.posInt(0)
	view, err := native.db.RuleAttachView(context.Background(), id, native.rt.loc)
	if err != nil {
		if errors.Is(err, store.ErrRuleNotFound) {
			return writeAppFailure(native, internal, core.RuleNotFound(id, native.rt.tr), wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if err := core.CheckRuleInPlace(view.Rule, native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	plan, axes, code, ok := ruleAttachPlan(native, v, internal, view, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	paroleID, code, ok := memoryApproval(native, v, internal,
		core.RuleRequiresApproval(view.Rule) && plan.EndChanged, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	result, err := native.db.RuleAttach(context.Background(), store.RuleAttachInput{
		ID: id, Plan: plan, Axes: axes, Before: view.Before, ParoleID: paroleID,
		By: v.globals.actor, Now: nowISO(native), Loc: native.rt.loc, Tr: native.rt.tr,
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("regle", ruleLineValue(result.Rule)),      //nolint:misspell // internal key, translated at the boundary
		fld("avant", core.StringValue(result.Before)), //nolint:misspell // internal key, translated at the boundary
		fld("apres", core.StringValue(result.After)),  //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// resolveRuleAccount is the account resolution of `services_rule.cible` (`_trouver_compte`).
func resolveRuleAccount(native nativeRead, ref string) (int64, *ruleTargetRefusal, error) {
	target, err := native.db.ResolveFollowTarget(context.Background(), "account", ref)
	if err != nil {
		return entityLookupRefusal(native, err, "compte") //nolint:misspell // genre label shared with Python
	}
	if target.AccountID == nil {
		return 0, nil, errors.New("account resolved to nothing")
	}
	return *target.AccountID, nil, nil
}

// resolveRuleSpace is the space resolution of `services_rule.cible`, `brief`, and `to-handle`.
func resolveRuleSpace(native nativeRead, ref string) (int64, *ruleTargetRefusal, error) {
	id, err := native.db.ResolveRuleSpace(context.Background(), ref)
	if err != nil {
		var refusal *store.GovernanceEntityError
		if errors.As(err, &refusal) && !refusal.Ambiguous {
			return 0, &ruleTargetRefusal{
				code: "introuvable", //nolint:misspell // internal error code
				reason: native.rt.tr.T("msg.services_regles.space_not_found",
					core.StringParam("ref", refusal.Ref)),
			}, nil
		}
		return entityLookupRefusal(native, err, "label.table.espace") //nolint:misspell // message key shared with Python
	}
	return id, nil, nil
}

// entityLookupRefusal maps a refused entity reference (`_unique`) to a target refusal.
func entityLookupRefusal(native nativeRead, err error, genreKey string) (int64, *ruleTargetRefusal, error) {
	var refusal *store.GovernanceEntityError
	if errors.As(err, &refusal) {
		candidates := refusal.Candidates
		if !refusal.Ambiguous {
			candidates = nil
		}
		return 0, entityRefusal(native, genreKey, refusal.Ref, candidates), nil
	}
	return 0, nil, err
}
