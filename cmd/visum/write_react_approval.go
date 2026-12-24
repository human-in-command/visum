// A gate refusal does not stop `react`: it accumulates with the other refusals. The approval is
// recorded before the guards are weighed; a dry run writes nothing.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"context"
	"errors"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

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

// The row of a refused bridge answer stays stored; a dry run reads the bridge and records nothing.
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

func (r *reactRun) gateFailure(err error) ([]core.Refusal, int, bool) {
	var refusals *core.RefusalsError
	if errors.As(err, &refusals) {
		return refusals.Refusals, 0, false
	}
	return nil, r.fail(err), true
}
