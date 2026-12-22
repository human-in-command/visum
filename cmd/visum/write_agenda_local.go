// The native local agenda writes (ported from `cmd_decision`, `cmd_bloc_lier` and `cmd_bloc_proposer_retrait` of
// `assistant/services_agenda.py`): `agenda decision`, `agenda block link` and `agenda block propose-removal`. An event
// that must be read again at its account (absent, or outside the collection window and stale) is read by the
// connector, before anything is written.
package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// agendaDecisionDecl is the native `agenda decision`.
func agendaDecisionDecl() verbDecl {
	return verbDecl{
		internal: "agenda decision", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options: []optDecl{
				{flag: "--decision", dest: "decision", kind: optChoice, choices: core.AgendaDecisions, required: true, help: "arg.agenda decision.decision"},
				{flag: "--reason", dest: "raison", kind: optText, help: "arg.raison"},                                        //nolint:misspell // internal dest name
				{flag: "--approval", dest: "parole", kind: optText, help: "arg.parole"},                                      //nolint:misspell // internal dest name
				{flag: "--source", dest: "source", kind: optChoice, choices: core.AgendaDecisionSources, help: "arg.source"}, //nolint:misspell // internal dest name
				{flag: "--series", dest: "serie", kind: optFlag, help: "arg.serie"},                                          //nolint:misspell // internal dest name
			},
			positionals: []posDecl{{name: "evenement", required: true, public: "event", help: "arg.evenement"}}, //nolint:misspell // internal dest name
		},
		native: agendaDecisionVerb,
	}
}

// agendaBlockLinkDecl is the native `agenda block link`.
func agendaBlockLinkDecl() verbDecl {
	return verbDecl{
		internal: "agenda bloc lier", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options: []optDecl{
				{flag: "--reason", dest: "raison", kind: optText, help: "arg.raison"},        //nolint:misspell // internal dest name
				{flag: "--confirmed", dest: "confirme", kind: optFlag, help: "arg.confirme"}, //nolint:misspell // internal dest name
				{flag: "--approval", dest: "parole", kind: optText, help: "arg.parole"},      //nolint:misspell // internal dest name
			},
			positionals: []posDecl{{name: "bloc", required: true, public: "block", help: "arg.bloc"}, {name: "invitation", required: true, help: "arg.invitation"}}, //nolint:misspell // internal dest names
		},
		native: agendaBlockLinkVerb,
	}
}

// agendaBlockProposeRemovalDecl is the native `agenda block propose-removal`.
func agendaBlockProposeRemovalDecl() verbDecl {
	return verbDecl{
		internal: "agenda bloc proposer-retrait",                                                                         //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{positionals: []posDecl{{name: "bloc", required: true, public: "block", help: "arg.bloc"}}}, //nolint:misspell // internal dest name
		native:   agendaBlockProposeRemovalVerb,
	}
}

// agendaCall carries one native agenda write: what the helpers need to answer a failure or hand over to Python.
type agendaCall struct {
	native   nativeRead
	v        *leafValues
	internal string
	wantJSON bool
	stdout   io.Writer
	stderr   io.Writer
	warnings []string
}

// findEvent is `trouver_evenement`: the event of a reference, read again at its account when it must be. It answers
// the exit code already written, and false when the command is over.
func (a *agendaCall) findEvent(ref string) (core.AgendaEvent, int, bool) {
	ctx := context.Background()
	ev, err := a.native.db.AgendaEventByRef(ctx, ref)
	var row *core.AgendaEvent
	switch {
	case err == nil:
		row = &ev
	case errors.Is(err, store.ErrEventNotFound):
	default:
		return core.AgendaEvent{}, agendaFailure(a.native, a.internal, err, a.wantJSON, a.stdout, a.stderr), false
	}
	if !core.NeedsAgendaReread(row, nowISO(a.native), core.AgendaCollectionDays, 0, a.native.rt.loc) {
		return ev, 0, true
	}
	return a.rereadEvent(ctx, ref, row, ev)
}

// rereadEvent is the on-demand read of an event that must be read again: at its account, or, on a trial database, with
// what the demo connector cannot do.
func (a *agendaCall) rereadEvent(ctx context.Context, ref string, row *core.AgendaEvent,
	ev core.AgendaEvent) (core.AgendaEvent, int, bool) {
	trial, _, err := a.native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return core.AgendaEvent{}, failUsage(a.native, a.internal, err.Error(), a.wantJSON, a.stdout, a.stderr), false
	}
	if trial == "1" {
		return a.readWithoutCapability(row, ev)
	}
	warnings, code, done := agendaRereadEventAtSource(ctx, a.native, a.v, a.internal, ref, row, a.wantJSON, a.stdout,
		a.stderr)
	if done {
		return core.AgendaEvent{}, code, false
	}
	a.warnings = append(a.warnings, warnings...)
	found, err := a.native.db.AgendaEventLookup(ctx, ref)
	if err != nil {
		return core.AgendaEvent{}, agendaFailure(a.native, a.internal, err, a.wantJSON, a.stdout, a.stderr), false
	}
	if found == nil {
		short := []rune(strings.TrimSpace(ref))
		reason := a.native.rt.tr.M("msg.services_agenda.event_not_found", //nolint:misspell // internal message key
			core.StringParam("ref", string(short[:min(len(short), 30)])),
			core.StringParam("systeme", connectorLabel(a.native))) //nolint:misspell // internal param names
		return core.AgendaEvent{}, failCode(a.native, a.internal, "evenement_introuvable", reason, a.wantJSON, a.stdout,
			a.stderr), false
	}
	return *found, 0, true
}

// readWithoutCapability is the on-demand read of a connector that cannot read one event (the demo one): a row in the
// database is used with a warning, an absent event is refused with what the connector cannot do.
func (a *agendaCall) readWithoutCapability(row *core.AgendaEvent, ev core.AgendaEvent) (core.AgendaEvent, int, bool) {
	tr := a.native.rt.tr
	detail := core.CapabilityMissingReason(demo.Name, "lire_evenement", tr) //nolint:misspell // capability key
	if row == nil {
		return core.AgendaEvent{}, failCode(a.native, a.internal, core.CodeUnsupportedCapability, detail, a.wantJSON, a.stdout, a.stderr), false
	}
	a.warnings = append(a.warnings, tr.T("msg.services_agenda.stale_row_used", core.StringParam("detail", detail)))
	return ev, 0, true
}

// fail writes one failure of the command.
func (a *agendaCall) fail(err error) int {
	return writeAppFailure(a.native, a.internal, err, a.wantJSON, a.stdout, a.stderr)
}

// approval runs the gate on the approval given with the command, when one was.
func (a *agendaCall) approval(reference *string) (store.MandateApproval, *gateOutcome) {
	if reference == nil {
		return store.MandateApproval{}, nil
	}
	return requireApproval(a.native, a.v, a.internal, reference, a.wantJSON, a.stdout, a.stderr)
}

// eventBrief is the event as the answers of the commands name it.
func eventBrief(native nativeRead, ev core.AgendaEvent, withAnswer bool) core.Value {
	fields := []core.Field{
		fld("id", core.IntValue(ev.ID)),
		fld("sujet", nullableTextValue(ev.Subject)),                             //nolint:misspell // internal key, translated at the boundary
		fld("debut_paris", core.StringValue(localInstant(ev.StartISO, native))), //nolint:misspell // internal key, translated at the boundary
	}
	if withAnswer {
		fields = append(fields, fld("reponse_titulaire", nullableTextValue(ev.OwnerAnswer))) //nolint:misspell // internal key, translated at the boundary
	}
	return objectOf(fields...)
}

// agendaDecisionVerb answers `agenda decision` (`cmd_decision`).
func agendaDecisionVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	a := &agendaCall{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr}
	ev, code, ok := a.findEvent(v.pos(0))
	if !ok {
		return code
	}
	tr := native.rt.tr
	reference := textOptPtr(v, "parole") //nolint:misspell // internal dest name
	source := core.DecisionSourceOf(v.choice("source"), reference != nil)
	decision := v.choice("decision")
	if err := core.CheckDecisionSource(decision, source, tr); err != nil {
		return a.fail(err)
	}
	if err := core.CheckDecisionApproval(source, reference != nil, tr); err != nil {
		return a.fail(err)
	}
	var approval store.MandateApproval
	if source == core.AgendaDecisionOwnerSource {
		var outcome *gateOutcome
		if approval, outcome = a.approval(reference); outcome != nil {
			return outcome.code
		}
	}
	key, err := core.AgendaDecisionKey(ev, v.flag("serie")) //nolint:misspell // internal dest name
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	result, err := native.db.AgendaDecisionWrite(context.Background(), store.AgendaDecisionWriteInput{
		Event: ev, Key: key, Decision: decision, Reason: textOptPtr(v, "raison"), Source: source, //nolint:misspell // internal dest name
		ApprovalID: approval.ID, By: v.globals.actor, NowISO: nowISO(native), Location: native.rt.loc,
	})
	if err != nil {
		return a.fail(err)
	}
	if result.Blocker != nil {
		return a.fail(core.DecisionBlockedRefusal(*result.Blocker, tr))
	}
	return a.answerDecision(ev, key, decision, source, result)
}

// answerDecision writes the answer of a decision note.
func (a *agendaCall) answerDecision(ev core.AgendaEvent, key, decision, source string,
	result store.AgendaDecisionWriteResult) int {
	tr := a.native.rt.tr
	outcome := "ecrite" //nolint:misspell // internal value, translated at the boundary
	if !result.Created {
		outcome = "inchangee" //nolint:misspell // internal value, translated at the boundary
		a.warnings = append(a.warnings, tr.T("msg.services_agenda.decision_unchanged",
			core.IntParam("id", result.Decision.ID)))
	}
	effect := tr.T("msg.services_agenda.effect_assistant")
	switch {
	case source == core.AgendaDecisionOwnerSource:
		effect = tr.T("msg.services_agenda.effect_owner")
	case decision == core.AgendaDecisionCalledOff:
		effect = tr.T("msg.services_agenda.effect_called_off")
	}
	conflicts := make([]core.Value, len(result.Conflicts))
	for i, c := range result.Conflicts {
		conflicts[i] = objectOf(fld("avec", nullableTextValue(c.With)), fld("minutes", core.IntValue(int64(c.Minutes)))) //nolint:misspell // internal key, translated at the boundary
	}
	data := objectOf(
		fld("decision", agendaDecisionValue(result.Decision)),
		fld("cle", core.StringValue(key)),                    //nolint:misspell // internal key, translated at the boundary
		fld("evenement", eventBrief(a.native, ev, false)),    //nolint:misspell // internal key, translated at the boundary
		fld("resultat", core.StringValue(outcome)),           //nolint:misspell // internal key, translated at the boundary
		fld("conflits_concernes", core.ListValue(conflicts)), //nolint:misspell // internal key, translated at the boundary
		fld("effet", core.StringValue(effect)),               //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(a.native, a.internal, data, a.warnings, a.wantJSON, a.stdout, a.stderr)
}

// findBlock is `_bloc_ou_refus`: the event of a reference, which must be a block or organized by the owner.
func (a *agendaCall) findBlock(ref string) (core.AgendaEvent, int, bool) {
	ev, code, ok := a.findEvent(ref)
	if !ok {
		return ev, code, false
	}
	if err := core.BlockRefusal(ev, a.native.rt.tr); err != nil {
		return ev, a.fail(err), false
	}
	return ev, 0, true
}

// agendaBlockLinkVerb answers `agenda block link` (`cmd_bloc_lier`).
func agendaBlockLinkVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	a := &agendaCall{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr}
	block, code, ok := a.findBlock(v.pos(0))
	if !ok {
		return code
	}
	invitation, code, ok := a.findEvent(v.pos(1))
	if !ok {
		return code
	}
	tr := native.rt.tr
	if err := core.LinkRefusal(block, invitation, tr); err != nil {
		return a.fail(err)
	}
	reference := textOptPtr(v, "parole") //nolint:misspell // internal dest name
	confirmed := v.flag("confirme")      //nolint:misspell // internal dest name
	if err := core.CheckLinkApproval(confirmed, reference != nil, tr); err != nil {
		return a.fail(err)
	}
	approval, outcome := a.approval(reference)
	if outcome != nil {
		return outcome.code
	}
	result, err := native.db.AgendaLinkWrite(context.Background(), store.AgendaLinkInput{
		Block: block, Invitation: invitation, Confirmed: confirmed, Reason: textOptPtr(v, "raison"), //nolint:misspell // internal dest name
		ApprovalID: approval.ID, By: v.globals.actor,
	})
	if err != nil {
		return a.fail(err)
	}
	if minutes, err := core.OverlapMinutes(block, invitation, native.rt.loc); err != nil {
		return a.fail(err)
	} else if minutes <= 0 {
		a.warnings = append(a.warnings, tr.T("msg.services_agenda.no_overlap"))
	}
	data := objectOf(
		fld("lien", core.ObjectValue(orderedObject(result.Link))), //nolint:misspell // internal key, translated at the boundary
		fld("cree", core.BoolValue(result.Created)),               //nolint:misspell // internal key, translated at the boundary
		fld("bloc", eventBrief(native, block, false)),             //nolint:misspell // internal key, translated at the boundary
		fld("invitation", eventBrief(native, invitation, true)),
		fld("suite", core.StringValue(tr.M("msg.services_agenda.link_next"))), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, a.warnings, wantJSON, stdout, stderr)
}

// agendaBlockProposeRemovalVerb answers `agenda block propose-removal` (`cmd_bloc_proposer_retrait`).
func agendaBlockProposeRemovalVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	a := &agendaCall{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr}
	block, code, ok := a.findBlock(v.pos(0))
	if !ok {
		return code
	}
	tr := native.rt.tr
	now := nowISO(native)
	ids, err := native.db.AgendaProposeRemoval(context.Background(), block.ID, now, v.globals.actor)
	if errors.Is(err, store.ErrBlockNotLinked) {
		return a.fail(&core.AppError{Reason: tr.M("msg.services_agenda.block_not_linked", core.IntParam("id", block.ID))})
	}
	if err != nil {
		return a.fail(err)
	}
	data := objectOf(
		fld("bloc", core.IntValue(block.ID)),                                      //nolint:misspell // internal key, translated at the boundary
		fld("retrait_propose_paris", core.StringValue(localInstant(now, native))), //nolint:misspell // internal key, translated at the boundary
		fld("liens", int64ListValue(ids)),                                         //nolint:misspell // internal key, translated at the boundary
		fld("suite", core.StringValue(tr.M("msg.services_agenda.removal_next"))),  //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, a.warnings, wantJSON, stdout, stderr)
}
