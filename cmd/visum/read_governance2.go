// The native read-only governance commands, middle part (issue #401): the automatic-send switch,
// the adoption phase and pre-flights. The switch and phase writes are native since #408
// (write_settings.go); `preflight cancel` and `preflight confirm` are native (write_preflight*.go),
// and `preflight open` answers core, chat, mail, and calendar actions natively (write_preflight_open*.go).
package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// --- auto and phase ---

// autoStateLeaf is `auto state`.
func autoStateLeaf() verbDecl {
	return verbDecl{
		internal: "auto etat", //nolint:misspell // internal command name, translated at the boundary
		native:   autoStateVerb,
	}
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

// phaseShowLeaf is `phase show`.
func phaseShowLeaf() verbDecl {
	return verbDecl{
		internal: "phase voir", //nolint:misspell // internal command name, translated at the boundary
		native:   phaseShowVerb,
	}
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

// preflightListLeaf is `preflight list`.
func preflightListLeaf() verbDecl {
	return verbDecl{
		internal: "preflight lister", //nolint:misspell // internal command name, shared with Python
		decl: commandDecl{options: []optDecl{
			{flag: "--state", dest: "etat", kind: optChoice, choices: core.PreflightStates, help: "arg.etat"}, //nolint:misspell // internal dest name
			{flag: "--limit", dest: "limite", kind: optInt, help: "arg.limite"},                               //nolint:misspell // internal dest name
		}},
		native: preflightListVerb,
	}
}

// preflightShowLeaf is `preflight show`.
func preflightShowLeaf() verbDecl {
	return verbDecl{
		internal: "preflight voir", //nolint:misspell // internal command name, shared with Python
		decl:     commandDecl{positionals: []posDecl{{name: "reference", required: true, help: "arg.preflight show.reference"}}},
		native:   preflightShowVerb,
	}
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
	contexte, ok := core.PreflightContextValue(result.RenderedContext)
	if !ok {
		contexte = rawJSONValue(result.RenderedContext)
	}
	obj.Set("contexte_rendu", contexte) //nolint:misspell // internal key, translated at the boundary
	id, err := core.ParsePreflightReference(ref)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	creator, err := creatorValue(native, core.OwnedPreflight, id)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	obj.Set("created_by_key", creator)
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

// creatorValue is the label of the key that created a pre-flight or a proposal, null when none did (#796).
func creatorValue(native nativeRead, table string, id int64) (core.Value, error) {
	label, err := native.db.CreatorLabel(context.Background(), table, id)
	if err != nil || label == "" {
		return core.NullValue(), err
	}
	return core.StringValue(label), nil
}
