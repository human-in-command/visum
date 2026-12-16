// The native read-only governance commands, middle part (issue #401): the automatic-send switch,
// the adoption phase and pre-flights. Write verbs stay with Python.
package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// --- auto and phase ---

// runAuto answers the `auto` group.
func runAuto(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, autoGroupDecl())
}

func autoGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"resume": {internal: "auto reprendre"}, //nolint:misspell // internal command name, translated at the boundary
		"state": {
			internal: "auto etat", //nolint:misspell // internal command name, translated at the boundary
			native:   autoStateVerb,
		},
		"suspend": {internal: "auto suspendre"}, //nolint:misspell // internal command name, translated at the boundary
	}
	return groupDecl{object: "auto", verbs: verbs, order: sortedVerbs(verbs)}
}

// autoStateVerb answers `auto state` natively.
func autoStateVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.AutoState(context.Background(), store.AutoStateOptions{Now: nowISO(native)})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("suspendu", core.BoolValue(result.Suspended)), //nolint:misspell // internal key, translated at the boundary
		fld("phase", core.StringValue(result.Phase)),
		fld("mandats_actifs", core.IntValue(result.ActiveMandates)),              //nolint:misspell // internal key, translated at the boundary
		fld("lignes_auto_actives", core.IntValue(int64(result.ActiveAutoLines))), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// runPhase answers the `phase` group.
func runPhase(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, phaseGroupDecl())
}

func phaseGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"set": {internal: "phase poser"}, //nolint:misspell // internal command name, translated at the boundary
		"show": {
			internal: "phase voir", //nolint:misspell // internal command name, translated at the boundary
			native:   phaseShowVerb,
		},
	}
	return groupDecl{object: "phase", verbs: verbs, order: sortedVerbs(verbs)}
}

// phaseShowVerb answers `phase show` natively.
func phaseShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.PhaseShow(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("phase", core.StringValue(result.Phase)),
		fld("comptes_rendus", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("apres_chaque", core.BoolValue(result.Reports.AfterEach)), //nolint:misspell // internal key, translated at the boundary
			fld("quotidien", core.BoolValue(result.Reports.Daily)),        //nolint:misspell // internal key, translated at the boundary
			fld("hebdo", core.BoolValue(result.Reports.Weekly)),           //nolint:misspell // internal key, translated at the boundary
		)),
		fld("reveil_message_entrant", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("reglage", core.BoolValue(result.IncomingMessageWakeup.Setting)), //nolint:misspell // internal key, translated at the boundary
			fld("phase", core.StringValue(result.IncomingMessageWakeup.Phase)),
			fld("actif", core.BoolValue(result.IncomingMessageWakeup.Active)), //nolint:misspell // internal key, translated at the boundary
			fld("note", core.StringValue(result.IncomingMessageWakeup.Note)),
		)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// --- preflight ---

// runPreflight answers the `preflight` group.
func runPreflight(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, preflightGroupDecl())
}

func preflightGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"cancel":  {internal: "preflight annuler"},   //nolint:misspell // internal command name, shared with Python
		"confirm": {internal: "preflight confirmer"}, //nolint:misspell // internal command name, shared with Python
		"list": {
			internal: "preflight lister", //nolint:misspell // internal command name, shared with Python
			decl: commandDecl{options: []optDecl{
				{flag: "--state", dest: "etat", kind: optChoice, choices: core.PreflightStates}, //nolint:misspell // internal dest name
				{flag: "--limit", dest: "limite", kind: optInt},                                 //nolint:misspell // internal dest name
			}},
			native: preflightListVerb,
		},
		"open": {internal: "preflight ouvrir"}, //nolint:misspell // internal command name, shared with Python
		"show": {
			internal: "preflight voir", //nolint:misspell // internal command name, shared with Python
			decl:     commandDecl{positionals: []posDecl{{name: "reference", required: true}}},
			native:   preflightShowVerb,
		},
	}
	return groupDecl{object: "preflight", verbs: verbs, order: sortedVerbs(verbs)}
}

// preflightNotFoundReason is the refusal of an unreadable or absent pre-flight reference.
func preflightNotFoundReason(native nativeRead, ref string) string {
	return native.rt.tr.T("erreur.preflight.introuvable", core.StringParam("ref", ref)) //nolint:misspell // internal message key and param name
}

// preflightListVerb answers `preflight list` natively.
func preflightListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	sink := &warnSink{}
	result, err := native.db.PreflightList(context.Background(), store.PreflightListOptions{
		State:    v.choice("etat"),     //nolint:misspell // internal dest name
		Limit:    v.limitPtr("limite"), //nolint:misspell // internal dest name
		Now:      nowISO(native),
		Location: native.rt.loc,
		Warn:     sink.add,
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Preflights))
	for i, summary := range result.Preflights {
		values[i] = preflightSummaryValue(summary)
	}
	data := objectOf(
		fld("preflights", core.ListValue(values)),
		fld("total", core.IntValue(int64(result.Total))),
		fld("tronque", core.BoolValue(result.Truncated)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, sink.lines, wantJSON, stdout, stderr)
}

// preflightShowVerb answers `preflight show` natively.
func preflightShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ref := v.pos(0)
	result, err := native.db.PreflightShow(context.Background(), ref, store.PreflightShowOptions{
		Now:      nowISO(native),
		Location: native.rt.loc,
	})
	if err != nil {
		if errors.Is(err, store.ErrPreflightNotFound) {
			reason := preflightNotFoundReason(native, ref)
			return failCode(native, internal, "preflight_introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	obj := preflightSummaryValue(result.PreflightSummary).Object
	obj.Set("texte_sha256", nullableTextValue(result.TextSHA256))      //nolint:misspell // internal key, translated at the boundary
	obj.Set("texte_confirme", nullableTextValue(result.ConfirmedText)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("contexte_rendu", rawJSONValue(result.RenderedContext))    //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, core.ObjectValue(obj), nil, wantJSON, stdout, stderr)
}

// preflightSummaryValue is one pre-flight as listed and shown (`_resume`).
func preflightSummaryValue(summary core.PreflightSummary) core.Value {
	return objectOf(
		fld("reference", core.StringValue(summary.Reference)),
		fld("etat", core.StringValue(summary.State)), //nolint:misspell // internal key, translated at the boundary
		fld("action", core.StringValue(summary.Action)),
		fld("canal", core.IntValue(summary.ChannelID)),            //nolint:misspell // internal key, translated at the boundary
		fld("destinataires", stringListValue(summary.Recipients)), //nolint:misspell // internal key, translated at the boundary
		fld("sujet", core.StringValue(summary.TopicText)),         //nolint:misspell // internal key, translated at the boundary
		fld("engagement", core.StringValue(summary.Commitment)),   //nolint:misspell // internal key, translated at the boundary
		fld("message", int64PtrValue(summary.MessageID)),
		fld("cree_paris", nullableTextValue(summary.CreatedAtLocal)),       //nolint:misspell // internal key, translated at the boundary
		fld("expire_paris", nullableTextValue(summary.ExpiresLocal)),       //nolint:misspell // internal key, translated at the boundary
		fld("confirme_paris", nullableTextValue(summary.ConfirmedAtLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("consomme_paris", nullableTextValue(summary.ConsumedAtLocal)),  //nolint:misspell // internal key, translated at the boundary
		fld("envoi", int64PtrValue(summary.SendID)),                        //nolint:misspell // internal key, translated at the boundary
		fld("par", core.StringValue(summary.By)),                           //nolint:misspell // internal key, translated at the boundary
		fld("evenement", int64PtrValue(summary.EventID)),                   //nolint:misspell // internal key, translated at the boundary
	)
}
