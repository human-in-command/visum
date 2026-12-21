// The switch of mark of the native `send` (ported from `surcharge_marque` of `assistant/services_envoi.py`): the mark
// asked replaces the mark of the matrix even when it is refused. A mail has none, marked is free, ninja is imposed by
// the code in the notes chat and in a guarded channel, and needs the owner's approval elsewhere: the approval is
// required (`exiger_ligne`), then bound to the switch (`refus_liaison_surcharge`): from the bridge, in the owner's
// thread, and used for one switch only. Every refusal of the approval is gathered with the others, prefixed.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"context"
	"errors"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// markSwitch is what the switch of mark decided: its refusals, the approval behind it (nil without), and whether the
// step belongs to Python.
type markSwitch struct {
	refusals []core.Refusal
	approval *int64
	handOver bool
}

// markOverride decides the mark of the send and the approval behind a switch to ninja.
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
		return r.simulatedOverrideApproval()
	}
	if handOver, err := r.deliveredByPython(ctx, c); handOver || err != nil {
		return markSwitch{handOver: handOver}, err
	}
	return r.overrideApproval(ctx)
}

// deliveredByPython says, before the approval is recorded, whether the delivery would be handed to Python (no
// native write, or a report over the bridge right after the send): Python would then record the approval again.
func (r *sendRun) deliveredByPython(ctx context.Context, c *sendCheck) (bool, error) {
	if r.writer() == nil {
		return true, nil
	}
	_, handOver, err := r.planReport(ctx, c)
	return handOver, err
}

// simulatedOverrideApproval is the dry-run half of the gate (`exiger_ligne` with simuler): with `[approval] verify =
// none` the approval is declared, never stored, never used, and bound to no thread; the owner's thread is still read,
// so a broken bridge configuration fails as in Python. Any other mode checks a verified approval without storing it,
// which only Python does.
func (r *sendRun) simulatedOverrideApproval() (markSwitch, error) {
	if r.verify != core.ApprovalVerifyNone {
		return markSwitch{handOver: true}, nil
	}
	tr := r.native.rt.tr
	reference := r.v.text("parole")
	if _, err := core.DeclaredApprovalText(&reference, tr); err != nil {
		var refused *core.RefusalsError
		if errors.As(err, &refused) {
			return markSwitch{refusals: core.OverrideApprovalRefusals(refused.Refusals, tr)}, nil
		}
		return markSwitch{}, err
	}
	thread, err := ownerThreadText(r.native)
	if err != nil {
		return markSwitch{}, err
	}
	declared := core.ApprovalRow{Source: core.ApprovalSourceDeclared}
	return markSwitch{refusals: core.OverrideApprovalRefusals(core.ApprovalOverrideRefusals(declared, thread, false, tr),
		tr)}, nil
}

// overrideApproval requires the approval (`exiger`: declared and recorded, read in the notes chat, or verified
// through the bridge), then binds it to the switch. A refusal of the gate or of the binding is gathered.
func (r *sendRun) overrideApproval(ctx context.Context) (markSwitch, error) {
	tr := r.native.rt.tr
	reference := r.v.text("parole")
	plan, err := core.PlanApproval(r.native.conf.Opt("approval", "verify"), r.native.conf.Opt("notification", "mode"),
		&reference, tr)
	var id int64
	if err == nil {
		id, err = r.requireOverrideApproval(ctx, plan)
	}
	var refused *core.RefusalsError
	if errors.As(err, &refused) {
		return markSwitch{refusals: core.OverrideApprovalRefusals(refused.Refusals, tr)}, nil
	}
	if err != nil {
		return markSwitch{}, err
	}
	record, found, err := r.native.db.ApprovalByID(ctx, id)
	if err != nil {
		return markSwitch{}, err
	}
	if !found {
		return markSwitch{}, errors.New("send: the approval of the switch of mark is not stored")
	}
	used, err := r.native.db.MarkOverrideApprovalUsed(ctx, id)
	if err != nil {
		return markSwitch{}, err
	}
	thread, err := ownerThreadText(r.native)
	if err != nil {
		return markSwitch{}, err
	}
	if refusals := core.ApprovalOverrideRefusals(record.Row(), thread, used, tr); len(refusals) > 0 {
		return markSwitch{refusals: core.OverrideApprovalRefusals(refusals, tr)}, nil
	}
	return markSwitch{refusals: []core.Refusal{}, approval: &id}, nil
}

// requireOverrideApproval performs the step of the gate and answers the stored approval.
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
