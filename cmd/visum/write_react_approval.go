// The owner's approval gate of the native `react` (ported from `exiger_ligne` of `assistant/paroles.py`, as
// `cmd_reagir` calls it): a declared approval is weighed as given, one of the notes chat is checked in the database.
// A refusal of the gate does not stop the command: it answers the refusals to accumulate, exactly as Python adds the
// refusals of `exiger_ligne`. Outside a dry run the approval is recorded, as Python records it before the guards are
// weighed; in a dry run nothing is written. A bridge reference is verified through the control bridge, read-only in
// a dry run.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"context"
	"errors"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// reactApprovalGate runs the owner's approval gate on a given `--approval` (nil when it never stood): it answers the
// evidence, the refusals to accumulate, or the outcome already written. The granted approval's id is kept on the run
// for the trace and the history of the write.
func (r *reactRun) reactApprovalGate(ctx context.Context) (*core.ApprovalEvidence, []core.Refusal, int, bool) {
	if !r.v.has("parole") {
		return nil, nil, 0, false
	}
	tr := r.native.rt.tr
	plan, err := core.PlanApproval(r.native.conf.Opt("approval", "verify"), r.native.conf.Opt("notification", "mode"),
		textOptPtr(r.v, "parole"), tr)
	if err != nil {
		gateRefusals, code, done := r.gateFailure(err)
		return nil, gateRefusals, code, done
	}
	switch plan.Step { //nolint:exhaustive // every step of the plan is weighed below
	case core.ApprovalDeclare:
		return r.declaredApproval(ctx, plan)
	case core.ApprovalCheckNotes:
		return r.notesApproval(ctx, plan)
	default:
		return r.bridgeApprovalGate(ctx, plan)
	}
}

// declaredApproval weighs a declared approval (`verify = none`): refused when blank, outside a dry run recorded as
// given, exactly as `declarer` records it.
func (r *reactRun) declaredApproval(ctx context.Context, plan core.ApprovalPlan) (*core.ApprovalEvidence, []core.Refusal, int, bool) {
	tr := r.native.rt.tr
	if strings.TrimSpace(plan.Text) == "" {
		return nil, []core.Refusal{{Code: core.CodeApprovalMissing,
			Reason: tr.T("refus.parole.absente_declaree"), Rule: tr.T("regle.parole_titulaire")}}, 0, false
	}
	declared := core.ApprovalEvidence{Present: true, CheckStatus: core.ApprovalStatusUnverified,
		Source: core.ApprovalSourceDeclared}
	if r.v.flag("simuler") {
		if err := r.native.db.RequireDesignated(ctx, plan.Text); err != nil {
			gateRefusals, code, done := r.gateFailure(err)
			return nil, gateRefusals, code, done
		}
		return &declared, nil, 0, false
	}
	id, err := r.native.db.DeclareApproval(ctx, plan.Text)
	if err != nil {
		gateRefusals, code, done := r.gateFailure(err)
		return nil, gateRefusals, code, done
	}
	r.approvalID = &id
	return &declared, nil, 0, false
}

// notesApproval weighs an approval of the notes chat: checked read-only in a dry run (`stocker=False`), checked and
// recorded for a real reaction (`controler_notes`).
func (r *reactRun) notesApproval(ctx context.Context, plan core.ApprovalPlan) (*core.ApprovalEvidence, []core.Refusal, int, bool) {
	if r.v.flag("simuler") {
		evidence, err := r.native.db.ReactNotesApproval(ctx, plan.NotesID, r.native.rt.tr)
		if err != nil {
			gateRefusals, code, done := r.gateFailure(err)
			return nil, gateRefusals, code, done
		}
		return &evidence, nil, 0, false
	}
	id, err := r.native.db.CheckNotesApproval(ctx, plan.NotesID, nowISO(r.native), r.native.rt.tr)
	if err != nil {
		gateRefusals, code, done := r.gateFailure(err)
		return nil, gateRefusals, code, done
	}
	r.approvalID = &id
	evidence := core.ApprovalEvidence{Present: true, CheckStatus: core.ApprovalStatusVerified,
		Source: core.ApprovalSourceNotes}
	return &evidence, nil, 0, false
}

// bridgeApprovalGate weighs an approval verified through the control bridge (`controler`): read through the bridge
// without recording in a dry run, checked and recorded for a real reaction. A refusal of the check accumulates like
// any gate refusal; the row of a refused bridge answer stays stored, as Python stores it before refusing.
func (r *reactRun) bridgeApprovalGate(ctx context.Context, plan core.ApprovalPlan) (*core.ApprovalEvidence, []core.Refusal, int, bool) {
	var record store.ApprovalRecord
	var err error
	if r.v.flag("simuler") {
		record, err = checkBridgeApprovalDryRun(ctx, r.native, plan.Thread, plan.Message)
	} else {
		record, err = bridgeApproval(r.native, plan.Thread, plan.Message)
	}
	if err != nil {
		gateRefusals, code, done := r.gateFailure(err)
		return nil, gateRefusals, code, done
	}
	evidence := core.ApprovalEvidence{Present: true, CheckStatus: record.CheckStatus, Source: record.Source}
	if !r.v.flag("simuler") {
		id := record.ID
		r.approvalID = &id
	}
	return &evidence, nil, 0, false
}

// gateFailure answers a failure of the approval gate: a refusal is the gate's answer (the command goes on with it,
// carried back through the refusals), anything else stops the command with the outcome already written.
func (r *reactRun) gateFailure(err error) ([]core.Refusal, int, bool) {
	var refusals *core.RefusalsError
	if errors.As(err, &refusals) {
		return refusals.Refusals, 0, false
	}
	return nil, r.fail(err), true
}
