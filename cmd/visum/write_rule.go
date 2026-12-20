// The native rule writes (ported from `assistant/services_rule.py`): `rule add` (`cmd_ajouter`), `rule remove`
// (`cmd_retirer`) and `rule confirm` (`cmd_confirmer`). The guardrails are the core's, the SQL the store's;
// this file reads the options, gates the owner's approval exactly where Python does, and formats the response.

package main

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// ruleAddDecl is the native `rule add <text> --moment ... [targets] [--until ...] [--rank N] [--quote ...] [--replaces ...] [--ticket ...] [--approval ...]`.
func ruleAddDecl() verbDecl {
	options := []optDecl{{flag: "--moment", dest: "moment", kind: optAppendChoice, choices: core.RuleMoments, required: true, help: "when it matters, repeatable"}}
	options = append(options, ruleTargetOptions()...)
	options = append(options,
		optDecl{flag: "--until", dest: "jusqu_a", kind: optText, help: "last day it applies, YYYY-MM-DD, or an ISO time (default: no end)"}, //nolint:misspell // internal dest name
		optDecl{flag: "--rank", dest: "rang", kind: optInt, help: "display order among the general rules, the smallest first"},              //nolint:misspell // internal dest name
		optDecl{flag: "--quote", dest: "citation", kind: optText, help: "the owner's own sentence, kept to the letter (needs --approval)"},  //nolint:misspell // internal dest name
		optDecl{flag: "--replaces", dest: "remplace", kind: optAppendInt, help: "id of a rule this one replaces, repeatable"},               //nolint:misspell // internal dest name
		optDecl{flag: "--ticket", dest: "ticket", kind: optText, help: "ticket referencing the rule"},                                       //nolint:misspell // internal dest name
		approvalOption(false),
	)
	return verbDecl{
		internal: "rule ajouter", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "text", required: true, help: "the rule, one sentence (25 words advised)"}},
			options:     options,
		},
		native: ruleAddVerb,
	}
}

// ruleRemoveDecl is the native `rule remove <id> [--reason ...] [--approval ...]`.
func ruleRemoveDecl() verbDecl {
	return verbDecl{
		internal: "rule retirer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true}},
			options: []optDecl{
				{flag: "--reason", dest: "raison", kind: optText, help: "why the rule is removed"},
				approvalOption(false),
			},
		},
		native: ruleRemoveVerb,
	}
}

// ruleConfirmDecl is the native `rule confirm <id> --approval <reference>`.
func ruleConfirmDecl() verbDecl {
	return verbDecl{
		internal: "rule confirmer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true}},
			options:     []optDecl{approvalOption(true)},
		},
		native: ruleConfirmVerb,
	}
}

// ruleForWrite reads the rule a write targets: the refusal is already written when it is not there.
func ruleForWrite(native nativeRead, internal string, id int64, wantJSON bool, stdout, stderr io.Writer) (core.StoredRule, int, bool) {
	rule, err := native.db.RuleForWrite(context.Background(), id)
	if err != nil {
		if errors.Is(err, store.ErrRuleNotFound) {
			return rule, writeAppFailure(native, internal, core.RuleNotFound(id, native.rt.tr), wantJSON, stdout, stderr), false
		}
		return rule, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	return rule, 0, true
}

// ruleRemoveVerb answers `rule remove`: the owner's approval is required when the owner stated the rule.
func ruleRemoveVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	id := v.posInt(0)
	rule, code, ok := ruleForWrite(native, internal, id, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	if err := core.CheckRuleInPlace(rule, native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	paroleID, code, ok := memoryApproval(native, v, internal, core.RuleRequiresApproval(rule), wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	err := native.db.RuleRemove(context.Background(), id, v.text("raison"), paroleID, v.globals.actor, nowISO(native)) //nolint:misspell // internal dest name
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(fld("id", core.IntValue(id)), fld("retiree", core.BoolValue(true))) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// ruleConfirmVerb answers `rule confirm`: the owner's approval is always required, and a rule the owner already
// stated is refused before the approval is looked at.
func ruleConfirmVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	id := v.posInt(0)
	rule, code, ok := ruleForWrite(native, internal, id, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	if err := core.CheckRuleConfirmable(rule, native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	paroleID, code, ok := memoryApproval(native, v, internal, true, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	line, err := native.db.RuleConfirm(context.Background(), id, paroleID, v.globals.actor, nowISO(native),
		native.rt.loc, native.rt.tr)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(fld("regle", ruleLineValue(line))) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// ruleAddVerb answers `rule add`: validates text and targets, checks all replacements before asking
// approval, runs the similar-rule search, writes rule + targets + replacements in one transaction, and
// formats the answer.
func ruleAddVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	if _, err := core.RuleAddText(v.pos(0), native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	targets, refusal, err := resolveRuleTargets(native, v)
	if refusal != nil {
		return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
	}
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	replaceIDs, err := parseInt64List(v.all("remplace")) //nolint:misspell // internal dest name
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	existing, err := native.db.RulesForWrite(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	plan, err := core.PlanRuleAdd(core.RuleAddInput{
		Text: v.pos(0), Moments: v.all("moment"), Targets: targets,
		EndText: textOptPtr(v, "jusqu_a"), Rank: int64OptPtr(v, "rang"), //nolint:misspell // internal dest names
		Quote: textOptPtr(v, "citation"), Ticket: textOptPtr(v, "ticket"),
		ReplaceIDs: replaceIDs, Existing: existing, Now: nowISO(native), Loc: native.rt.loc,
	}, native.rt.tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	paroleID, code, ok := memoryApproval(native, v, internal, plan.NeedsApproval, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	similar, err := similarRulesForAdd(ctx, native, plan.Text, existing, plan.SimilarExcluded)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	result, err := native.db.RuleAdd(ctx, store.RuleAddInput{
		Text: plan.Text, Quote: plan.Quote, Moments: plan.Moments,
		Axes:     core.RuleAxesInOrder(targets, core.RuleAttachAxisOrder),
		ParoleID: paroleID, EndsAt: plan.EndsAt, Rank: plan.Rank, Ticket: plan.Ticket,
		ReplaceIDs: plan.ReplaceIDs, By: v.globals.actor, Now: nowISO(native),
		Loc: native.rt.loc, Tr: native.rt.tr,
	})
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, ruleAddResponse(native, plan, result, similar), nil, wantJSON, stdout, stderr)
}

// similarRulesForAdd looks up the up-to-3 active rules closest to text (`_ressemblantes`).
func similarRulesForAdd(ctx context.Context, native nativeRead, text string, existing []core.StoredRule,
	excluded map[int64]bool) ([]core.StoredRule, error) {
	settings := searchONNXSettings(native.rt.conf)
	settings.Model = learningEmbeddingModel(native)
	embedder, closer, _, _ := openSearchEmbedderForQuery(ctx, native, settings)
	if closer != nil {
		defer func() { _ = closer() }()
	}
	exclude := make(map[core.SearchKey]bool, len(excluded))
	for id := range excluded {
		exclude[core.SearchKey{Table: "rule", ID: id}] = true
	}
	answer, err := native.db.Search(ctx, store.SearchOptions{
		Query: text, Types: []string{"rule"}, Limit: 3,
		Embedder: embedder, Model: settings.Model, Location: native.rt.loc, Exclude: exclude,
	})
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]core.StoredRule, len(existing))
	for _, r := range existing {
		byID[r.ID] = r
	}
	out := make([]core.StoredRule, 0, len(answer.Results))
	for _, item := range answer.Results {
		if r, ok := byID[item.ID]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

func ruleAddResponse(native nativeRead, plan core.RuleAddPlan, result store.RuleAddResult,
	similar []core.StoredRule) core.Value {
	obj := core.NewOrderedObject(
		fld("regle", ruleLineValue(result.Rule)), //nolint:misspell // internal key, translated at the boundary
	)
	if len(plan.ReplaceIDs) > 0 {
		obj.Set("remplace", int64ListValue(plan.ReplaceIDs)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("memes_cibles", shortRulesValue(plan.SameTargets)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("ressemblantes", objectOf(                         //nolint:misspell // internal key, translated at the boundary
		fld("incertain", core.BoolValue(true)),
		fld("regles", shortRulesValue(similar)), //nolint:misspell // internal key, translated at the boundary
	))
	if len(plan.SameTargets) > 0 || len(similar) > 0 {
		obj.Set("etape_suivante", core.StringValue(core.RuleReplaceHint(result.Rule.ID, native.rt.tr))) //nolint:misspell // internal key, translated at the boundary
	}
	if plan.Advice != "" {
		obj.Set("conseil", core.StringValue(plan.Advice)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

func shortRulesValue(rules []core.StoredRule) core.Value {
	values := make([]core.Value, len(rules))
	for i, r := range rules {
		values[i] = objectOf(
			fld("id", core.IntValue(r.ID)),
			fld("texte", core.StringValue(r.Text)), //nolint:misspell // internal key, translated at the boundary
			fld("source", core.StringValue(r.Source)),
		)
	}
	return core.ListValue(values)
}

func parseInt64List(raw []string) ([]int64, error) {
	out := make([]int64, 0, len(raw))
	for _, s := range raw {
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}
