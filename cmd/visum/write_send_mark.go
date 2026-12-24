// The asked mark replaces the matrix's, even when refused. Ninja outside the notes chat and the guarded
// channels, where the code imposes it, needs the owner's approval: from the bridge, in the owner's
// thread, used for one switch only.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"context"
	"errors"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// approval is nil without one.
type markSwitch struct {
	refusals []core.Refusal
	approval *int64
}

func (r *sendRun) keepMarkApproval(c *sendCheck) {
	if c.markApproval != nil {
		r.native.db.KeepApproval(*c.markApproval)
	}
}

func (r *sendRun) markOverride(ctx context.Context, c *sendCheck) (markSwitch, error) {
	tr := r.native.rt.tr
	out := core.DecideMarkOverride(core.MarkOverride{Chosen: r.v.choice("marque"), Default: c.defaultMark,
		ChannelType: cmdRowString(r.target.Channel, "type"), GuardTypes: c.facts.GuardTypes}, tr)
	if out.Mark != "" {
		c.mode.Mark = out.Mark
	}
	if !out.NeedsApproval {
		return markSwitch{refusals: out.Refusals}, nil
	}
	if !r.v.has("parole") {
		_, err := core.PlanApproval(r.native.conf.Opt("approval", "verify"), r.native.conf.Opt("notification", "mode"),
			nil, tr)
		var refused *core.RefusalsError
		if errors.As(err, &refused) {
			return markSwitch{refusals: core.OverrideApprovalRefusals(refused.Refusals, tr)}, nil
		}
		if err == nil {
			err = errors.New("send: an absent approval was not refused")
		}
		return markSwitch{}, err
	}
	if r.simulated {
		return r.simulatedOverrideApproval(ctx)
	}
	return r.overrideApproval(ctx)
}

// The dry run checks the approval without writing anything to the database.
func (r *sendRun) simulatedOverrideApproval(ctx context.Context) (markSwitch, error) {
	tr := r.native.rt.tr
	reference := r.v.text("parole")
	plan, err := core.PlanApproval(r.native.conf.Opt("approval", "verify"), r.native.conf.Opt("notification", "mode"),
		&reference, tr)
	var record store.ApprovalRecord
	if err == nil {
		switch plan.Step {
		case core.ApprovalDeclare:
			record = store.ApprovalRecord{Source: core.ApprovalSourceDeclared}
			err = r.native.db.RequireDesignated(ctx, plan.Text)
		case core.ApprovalCheckNotes:
			record, err = r.native.db.CheckNotesApprovalDryRun(ctx, plan.NotesID, tr)
		case core.ApprovalAskBridge:
			record, err = checkBridgeApprovalDryRun(ctx, r.native, plan.Thread, plan.Message)
		default:
			err = errors.New("send: unknown approval step")
		}
	}
	return r.finishOverrideApproval(ctx, record, err)
}

// A refusal of the gate or of the binding is gathered with the others.
func (r *sendRun) overrideApproval(ctx context.Context) (markSwitch, error) {
	tr := r.native.rt.tr
	reference := r.v.text("parole")
	plan, err := core.PlanApproval(r.native.conf.Opt("approval", "verify"), r.native.conf.Opt("notification", "mode"),
		&reference, tr)
	var record store.ApprovalRecord
	if err == nil {
		var id int64
		if id, err = r.requireOverrideApproval(ctx, plan); err == nil {
			var found bool
			record, found, err = r.native.db.ApprovalByID(ctx, id)
			if err == nil && !found {
				err = errors.New("send: the approval of the switch of mark is not stored")
			}
		}
	}
	return r.finishOverrideApproval(ctx, record, err)
}

func (r *sendRun) finishOverrideApproval(ctx context.Context, record store.ApprovalRecord, err error) (markSwitch, error) {
	tr := r.native.rt.tr
	var refused *core.RefusalsError
	if errors.As(err, &refused) {
		return markSwitch{refusals: core.OverrideApprovalRefusals(refused.Refusals, tr)}, nil
	}
	if err != nil {
		return markSwitch{}, err
	}
	var approvalID *int64
	used := false
	if record.ID != 0 {
		id := record.ID
		approvalID = &id
		used, err = r.native.db.MarkOverrideApprovalUsed(ctx, id)
		if err == nil && !used {
			used, err = r.native.db.ApprovalClaimed(ctx, id) // already spent on another gated write (#742)
		}
		if err != nil {
			return markSwitch{}, err
		}
	}
	thread, err := ownerThreadText(r.native)
	if err != nil {
		return markSwitch{}, err
	}
	if refusals := core.ApprovalOverrideRefusals(record.Row(), thread, used, tr); len(refusals) > 0 {
		return markSwitch{refusals: core.OverrideApprovalRefusals(refusals, tr)}, nil
	}
	return markSwitch{refusals: []core.Refusal{}, approval: approvalID}, nil
}

func (r *sendRun) requireOverrideApproval(ctx context.Context, plan core.ApprovalPlan) (int64, error) {
	switch plan.Step {
	case core.ApprovalDeclare:
		return r.native.db.DeclareApproval(ctx, plan.Text)
	case core.ApprovalCheckNotes:
		return r.native.db.CheckNotesApproval(ctx, plan.NotesID, nowISO(r.native), r.native.rt.tr)
	case core.ApprovalAskBridge:
		var record store.ApprovalRecord
		record, err := bridgeApproval(r.native, plan.Thread, plan.Message)
		return record.ID, err
	default:
		return 0, errors.New("send: unknown approval step")
	}
}
