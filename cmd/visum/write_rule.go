// The native rule writes (ported from `assistant/services_rule.py`): `rule remove` (`cmd_retirer`) and `rule
// confirm` (`cmd_confirmer`). The guardrails are the core's, the SQL the store's; this file reads the options,
// gates the owner's approval exactly where Python does, and formats the response.

package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// ruleRemoveDecl is the native `rule remove <id> [--reason ...] [--approval ...]`.
func ruleRemoveDecl() verbDecl {
	return verbDecl{
		internal: "rule retirer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true}},
			options: []optDecl{
				{flag: "--reason", dest: "raison", kind: optText}, //nolint:misspell // internal dest name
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
