// The native follow-up rule writes (ported from `assistant/services_suivi.py`): `follow set`
// (`cmd_suivi_poser`) and `follow remove` (`cmd_suivi_retirer`). Pure validation and guardrails
// live in `internal/core`, SQL in `internal/store`; this file reads the options, resolves entity
// references, gates the owner's approval, and formats the response.

package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// followSetDecl is the native `follow set`.
func followSetDecl() verbDecl {
	return verbDecl{
		internal: "suivi poser", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--person", dest: "personne", kind: optText},                                            //nolint:misspell // internal dest name
			{flag: "--event-change", dest: "changement", kind: optText},                                    //nolint:misspell // internal dest name
			{flag: "--conversation", dest: "discussion", kind: optText},                                    //nolint:misspell // internal dest name
			{flag: "--domain", dest: "domaine", kind: optText},                                             //nolint:misspell // internal dest name
			{flag: "--team", dest: "equipe", kind: optText},                                                //nolint:misspell // internal dest name
			{flag: "--topic", dest: "sujet", kind: optText},                                                //nolint:misspell // internal dest name
			{flag: "--account", dest: "compte", kind: optText},                                             //nolint:misspell // internal dest name
			{flag: "--source-type", dest: "type_source", kind: optText},                                    //nolint:misspell // internal dest name
			{flag: "--level", dest: "niveau", kind: optChoice, choices: core.FollowLevels, required: true}, //nolint:misspell // internal dest name
			approvalOption(true),
		}},
		native: followSetVerb,
	}
}

// followRemoveDecl is the native `follow remove <id> --approval <reference>`.
func followRemoveDecl() verbDecl {
	return verbDecl{
		internal: "suivi retirer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true}},
			options:     []optDecl{approvalOption(true)},
		},
		native: followRemoveVerb,
	}
}

// followSetVerb answers `follow set` (`cmd_suivi_poser`).
func followSetVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	axes := map[string]string{
		"sender":       v.text("personne"),    //nolint:misspell // internal dest name
		"event_change": v.text("changement"),  //nolint:misspell // internal dest name
		"conversation": v.text("discussion"),  //nolint:misspell // internal dest name
		"domain":       v.text("domaine"),     //nolint:misspell // internal dest name
		"team":         v.text("equipe"),      //nolint:misspell // internal dest name
		"topic":        v.text("sujet"),       //nolint:misspell // internal dest name
		"account":      v.text("compte"),      //nolint:misspell // internal dest name
		"source_type":  v.text("type_source"), //nolint:misspell // internal dest name
	}
	axis, rawVal, err := core.SelectFollowAxis(axes, native.rt.tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	normVal, err := core.ValidateFollowTargetValue(axis, rawVal, native.rt.tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	target, err := native.db.ResolveFollowTarget(ctx, axis, normVal)
	if err != nil {
		return followEntityFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	level := v.choice("niveau") //nolint:misspell // internal dest name
	if err := core.ValidateFollowLevel(level, native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	result, err := native.db.FollowSet(ctx, target, level, approval.ID, v.globals.actor, nowISO(native))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	fields := []core.Field{
		fld("regle", followLineValue(result.Rule)), //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.Replaced) > 0 {
		fields = append(fields, fld("remplace", int64ListValue(result.Replaced))) //nolint:misspell // internal key, translated at the boundary
	}
	return succeed(native, internal, objectOf(fields...), nil, wantJSON, stdout, stderr)
}

// followRemoveVerb answers `follow remove` (`cmd_suivi_retirer`).
func followRemoveVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	id := v.posInt(0)
	ctx := context.Background()
	found, validTo, err := native.db.FollowRuleStatus(ctx, id)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if err := core.CanRemoveFollowRule(found, validTo, id, native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	removed, err := native.db.FollowRemove(ctx, id, approval.ID, v.globals.actor, nowISO(native))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(fld("retiree", followLineValue(removed))) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// followEntityFailure maps a refused entity reference (`_unique`) to its catalogue refusal.
func followEntityFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	var refusal *store.GovernanceEntityError
	if errors.As(err, &refusal) {
		genreKey := map[string]string{ //nolint:misspell // internal kind names, shared with Python
			"channel": "msg.services_regles.kind_channel",
			"person":  "msg.services_regles.kind_person",
			"topic":   "msg.services_regles.kind_topic",
			"compte":  "compte",
		}[refusal.Kind]
		candidates := refusal.Candidates
		if !refusal.Ambiguous {
			candidates = nil
		}
		failure := entityRefusal(native, genreKey, refusal.Ref, candidates)
		return failCode(native, internal, failure.code, failure.reason, wantJSON, stdout, stderr)
	}
	return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
}
