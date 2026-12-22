// Native `wakeup pace set` and `wakeup pace stop` commands (ported from `cmd_poser` and
// `cmd_arreter` in `assistant/services_rythme.py`).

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

func paceListDecl() verbDecl {
	return verbDecl{
		internal: "reveil rythme lister", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{},
		native:   paceListVerb,
	}
}

func paceSetDecl() verbDecl {
	return verbDecl{
		internal: "reveil rythme poser", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options: []optDecl{
				{flag: "--conversation", dest: "discussion", kind: optText, help: "arg.reveil rythme poser.discussion"}, //nolint:misspell // internal dest name
				{flag: "--team", dest: "equipe", kind: optText, help: "arg.reveil rythme poser.equipe"},                 //nolint:misspell // internal dest name
				{flag: "--topic", dest: "sujet", kind: optText, help: "arg.reveil rythme poser.sujet"},                  //nolint:misspell // internal dest name
				{flag: "--account", dest: "compte", kind: optText, help: "arg.reveil rythme poser.compte"},              //nolint:misspell // internal dest name
				{flag: "--every", dest: "toutes_les", kind: optText, required: true, help: "arg.reveil rythme poser.toutes-les"},
				{flag: "--until", dest: "jusqu_a", kind: optText, help: "arg.reveil rythme poser.jusqu-a"},
				{flag: "--reason", dest: "raison", kind: optText, required: true, help: "arg.reveil rythme poser.raison"}, //nolint:misspell // internal dest name
			},
		},
		native: paceSetVerb,
	}
}

func paceStopDecl() verbDecl {
	return verbDecl{
		internal: "reveil rythme arreter", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options:     []optDecl{{flag: "--all", dest: "tous", kind: optFlag, help: "arg.toutes"}}, //nolint:misspell // internal dest name
			positionals: []posDecl{{name: "id", required: false, isInt: true, help: "arg.wakeup pace stop.id"}},
		},
		native: paceStopVerb,
	}
}

func paceSetFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	if errors.Is(err, store.ErrPaceNotAGroup) {
		return failUsage(native, internal, native.rt.tr.T("msg.services_rythme.not_a_group"), wantJSON, stdout, stderr)
	}
	var refusal *store.GovernanceEntityError
	if errors.As(err, &refusal) {
		genreKey := map[string]string{ //nolint:misspell // internal kind names, shared with Python
			"channel": "msg.services_regles.kind_channel",
			"person":  "msg.services_regles.kind_person",
			"group":   "msg.services_regles.kind_group",
			"topic":   "msg.services_regles.kind_topic",
		}[refusal.Kind]
		if genreKey != "" {
			candidates := refusal.Candidates
			if !refusal.Ambiguous {
				candidates = nil
			}
			failure := entityRefusal(native, genreKey, refusal.Ref, candidates)
			return failCode(native, internal, failure.code, failure.reason, wantJSON, stdout, stderr)
		}
		tr := native.rt.tr
		if !refusal.Ambiguous {
			return failCode(native, internal, "introuvable", //nolint:misspell // internal error code
				tr.T("msg.services_regles.entity_not_found", core.StringParam("genre", refusal.Kind),
					core.StringParam("ref", refusal.Ref)), wantJSON, stdout, stderr)
		}
		return failCode(native, internal, "reference_ambigue", //nolint:misspell // internal error code
			tr.T("msg.services_regles.entity_ambiguous", core.StringParam("genre", refusal.Kind),
				core.StringParam("ref", refusal.Ref),
				core.StringParam("candidats", strings.Join(refusal.Candidates, "; "))), //nolint:misspell // locale parameter name
			wantJSON, stdout, stderr)
	}
	return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
}

func paceSetVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	tr := native.rt.tr
	axis, targetVal, ok := core.SelectPaceAxis(
		textOptVal(v, "discussion"), //nolint:misspell // internal dest name
		textOptVal(v, "equipe"),     //nolint:misspell // internal dest name
		textOptVal(v, "sujet"),      //nolint:misspell // internal dest name
		textOptVal(v, "compte"),     //nolint:misspell // internal dest name
	)
	if !ok {
		return failUsage(native, internal, tr.T("msg.services_rythme.one_target"), wantJSON, stdout, stderr)
	}
	reason, ok := core.NormalizePaceReason(textOptVal(v, "raison")) //nolint:misspell // internal dest name
	if !ok {
		return failUsage(native, internal, tr.T("msg.services_rythme.reason_required"), wantJSON, stdout, stderr)
	}
	minutes, err := core.ParsePaceMinutes(textOptVal(v, "toutes_les"))
	if err != nil {
		return failUsage(native, internal, tr.T("msg.regles.pace_every",
			core.IntParam("min", core.PaceMinMinutes), core.IntParam("max", core.PaceMaxMinutes/60)),
			wantJSON, stdout, stderr)
	}
	now := nowISO(native)
	endsAt, err := core.PaceEnd(textOptVal(v, "jusqu_a"), now, native.rt.loc)
	if err != nil {
		return failUsage(native, internal, tr.T("msg.regles.pace_until", core.IntParam("jours", core.PaceMaxDays)), //nolint:misspell // locale parameter name
			wantJSON, stdout, stderr)
	}
	result, err := native.db.PaceSet(context.Background(), store.PaceSetOptions{
		Axis: axis, TargetValue: targetVal, Minutes: minutes, Reason: reason,
		EndsAt: endsAt, By: v.globals.actor, NowISO: now, Loc: native.rt.loc,
	})
	if err != nil {
		return paceSetFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	fields := []core.Field{
		fld("rythme", paceLineValue(result.Pace)),           //nolint:misspell // internal key, translated at the boundary
		fld("groupes", core.IntValue(int64(result.Groups))), //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.Replaced) > 0 {
		replaced := make([]core.Value, len(result.Replaced))
		for i, id := range result.Replaced {
			replaced[i] = core.IntValue(id)
		}
		fields = append(fields, fld("remplace", core.ListValue(replaced))) //nolint:misspell // internal key, translated at the boundary
	}
	if result.BlindGroups > 0 {
		key := "msg.services_rythme.no_effect_some"
		if result.BlindGroups == result.Groups {
			key = "msg.services_rythme.no_effect"
		}
		fields = append(fields, fld("note", core.StringValue(tr.T(key,
			core.IntParam("n", int64(result.BlindGroups)), core.IntParam("total", int64(result.Groups))))))
	} else if result.Groups == 0 {
		fields = append(fields, fld("note", core.StringValue(tr.T("msg.services_rythme.no_group"))))
	}
	return succeed(native, internal, objectOf(fields...), nil, wantJSON, stdout, stderr)
}

func paceStopVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	var idPtr *int64
	if len(v.positionals) > 0 {
		id, err := strconv.ParseInt(strings.TrimSpace(v.positionals[0]), 10, 64)
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		idPtr = &id
	}
	all := v.flag("tous") //nolint:misspell // internal dest name
	if !core.ValidatePaceStopChoice(idPtr, all) {
		return failUsage(native, internal, native.rt.tr.T("msg.services_rythme.id_or_all"), wantJSON, stdout, stderr)
	}
	stopped, err := native.db.PaceStop(context.Background(), store.PaceStopOptions{
		ID: idPtr, All: all, By: v.globals.actor, NowISO: nowISO(native),
	})
	if err != nil {
		if errors.Is(err, store.ErrPaceNotFound) && idPtr != nil {
			return failCode(native, internal, "introuvable", //nolint:misspell // internal error code
				native.rt.tr.T("msg.services_rythme.not_found", core.IntParam("id", *idPtr)),
				wantJSON, stdout, stderr)
		}
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(stopped))
	for i, id := range stopped {
		values[i] = core.IntValue(id)
	}
	data := objectOf(fld("rythmes_arretes", core.ListValue(values))) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func textOptVal(v *leafValues, dest string) string {
	p := textOptPtr(v, dest)
	if p == nil {
		return ""
	}
	return *p
}
