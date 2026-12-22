// The real reaction of the native `react`, once every guardrail let it through (ported from the second half of
// `cmd_reagir` in `assistant/services_reaction.py`): the authorization of the pre-flight, the approval it rests on,
// the reservation, the one external write, then the release of the reservation after a failure that proves nothing
// left, or the uncertain line of the write journal after any other. A reaction that went out is completed here: its
// journal line, one transaction that records it, and the answer. On a trial database the separate demo write port
// refuses, as the trial connector does in Python; a connector without the reaction ability fails as a certain
// connector error, and the reservation is released.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"cmp"
	"context"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// reactDelivery is what the write of one reaction names: the approval trace it rests on and its reservation.
type reactDelivery struct {
	traceID  *int64
	approval string // `ref_parole`
	sendID   int64
}

// deliver reserves the reaction, writes it once, and settles the reservation by the outcome of the write.
func (r *reactRun) deliver(ctx context.Context, conn core.ConnectorRead, facts reactFacts, voieAuto bool,
	moved []core.ShownMessage) int {
	tr := r.native.rt.tr
	authorization, err := r.authorizeReact(facts)
	if err != nil {
		return r.fail(err)
	}
	d := &reactDelivery{}
	if d.traceID, d.approval, err = r.approvalTrace(ctx, facts, voieAuto); err != nil {
		return r.failStore(err)
	}
	if d.sendID, err = r.native.db.ReserveReaction(ctx, r.reservation(facts, voieAuto, d.traceID)); err != nil {
		return r.fail(err)
	}
	receipt, err := r.writeReact(ctx, conn, authorization, facts)
	if err == nil {
		err = core.ReactHTTPFailure(r.reactConnectorLabel(conn, facts), receipt.Status, tr)
	}
	if err != nil {
		return r.writeReactFailed(ctx, facts, d, err)
	}
	return r.completeReact(ctx, facts, d, receipt, moved, voieAuto)
}

// authorizeReact issues the authorization of the one write from the pre-flight presented (`autorisation_envoi`).
func (r *reactRun) authorizeReact(facts reactFacts) (core.WriteAuthorization, error) {
	var sealed *core.SealedPreflight
	if facts.preflight != nil {
		sealed = &facts.preflight.Sealed
	}
	write := core.AuthorizedWrite{Subject: r.activeSystem, Action: core.PreflightActionReaction,
		TargetRef: refOf(facts.channel)}
	return core.AuthorizeWrite(sealed, write, nowISO(r.native), r.native.rt.tr)
}

// approvalTrace is the approval the reaction rests on (`parole_trace`): the owner's given one, or else the one
// behind the mandate, with the reference the journal and the answer give (`ref_parole`). No approval row behind the
// id: the reaction names none, as `parole_trace` is then empty.
func (r *reactRun) approvalTrace(ctx context.Context, facts reactFacts, voieAuto bool) (*int64, string, error) {
	id := r.approvalID
	if id == nil && facts.mandate != nil {
		id = facts.mandate.ApprovalID
	}
	label := ""
	if id != nil {
		record, found, err := r.native.db.ApprovalByID(ctx, *id)
		if err != nil {
			return nil, "", err
		}
		if found {
			label = core.ApprovalLabel(record.Row(), r.native.rt.tr)
		} else {
			id = nil
		}
	}
	var mandateID, preflightID int64
	if facts.mode.MandateID != nil {
		mandateID = *facts.mode.MandateID
	}
	if facts.preflight != nil {
		preflightID = facts.preflight.Facts.ID
	}
	return id, core.SendApprovalReference(label, voieAuto, mandateID, preflightID), nil
}

// reservation is the reaction to reserve: no proposal, the approval trace, the pre-flight consumed on the seal.
func (r *reactRun) reservation(facts reactFacts, voieAuto bool, traceID *int64) store.ReactionReservation {
	return store.ReactionReservation{
		MessageID: mustIntRow(facts.message, "id"), ChannelID: mustIntRow(facts.channel, "id"),
		AccountID: intField(facts.channel, "compte_id"), SpaceID: intField(facts.channel, "espace_id"),
		Reaction: facts.reaction, Remove: facts.remove, AutoWay: voieAuto,
		MandateID: facts.mode.MandateID, RuleID: facts.mode.RuleID, ApprovalID: traceID,
		PreflightID: preflightIDOf(facts), Now: nowISO(r.native), Location: r.native.rt.loc, Translator: r.native.rt.tr}
}

// preflightIDOf is the consumed pre-flight of a reaction, 0 when none was presented.
func preflightIDOf(facts reactFacts) int64 {
	if facts.preflight == nil {
		return 0
	}
	return facts.preflight.Facts.ID
}

// writeReact is the one external call: the reaction set or removed on the message, of the connector that can react.
func (r *reactRun) writeReact(ctx context.Context, conn core.ConnectorRead, authorization core.WriteAuthorization,
	facts reactFacts) (core.WriteReceipt, error) {
	write := core.ReactionWrite{ChatRef: refOf(facts.channel),
		MessageRef: rowStringOf(facts.message, "ref_message"), Reaction: facts.reaction, Remove: facts.remove}
	if r.activeSystem == demo.Name {
		return demo.NewWrites(r.native.rt.tr).React(ctx, authorization, write)
	}
	writer, err := connectors.Ability[core.ConnectorReactions](conn, "reagir", r.native.rt.tr)
	if err != nil {
		return core.WriteReceipt{}, err
	}
	return writer.React(ctx, authorization, write)
}

// writeReactFailed settles a failed write: released when nothing left, kept with an uncertain journal line otherwise.
func (r *reactRun) writeReactFailed(ctx context.Context, facts reactFacts, d *reactDelivery, cause error) int {
	if !core.WriteMayHaveLeft(cause) {
		if err := r.native.db.ReleaseReaction(ctx, d.sendID); err != nil {
			return r.failStore(err)
		}
		return r.fail(cause)
	}
	r.journal(core.ReactJournalUncertainKind(r.activeSystem), r.channelLabel(), d.approval, facts.reaction)
	return r.fail(core.UncertainReactionFailure(d.sendID, cause, r.native.rt.tr))
}

// completeReact records a reaction that went out and answers it. The journal line comes first: a journal that cannot
// be written is a warning, the database records the reaction.
func (r *reactRun) completeReact(ctx context.Context, facts reactFacts, d *reactDelivery, receipt core.WriteReceipt,
	moved []core.ShownMessage, voieAuto bool) int {
	journal := r.journal(demoJournalKind(r.activeSystem, core.ReactJournalKind(r.activeSystem)), r.channelLabel(),
		d.approval, facts.reaction)
	givenID := int64(0)
	if r.approvalID != nil {
		givenID = *r.approvalID
	}
	deferred, err := r.native.db.CompleteReaction(ctx, store.ReactionCompletion{SendID: d.sendID,
		Status: receipt.Status, Reaction: facts.reaction, Remove: facts.remove, ApprovalID: givenID,
		PreflightID: preflightIDOf(facts), By: cmp.Or(r.v.globals.actor, "assistant"), Now: nowISO(r.native),
		Translator: r.native.rt.tr})
	if err != nil {
		return r.failStore(err)
	}
	if deferred != nil {
		r.warnings = append(r.warnings, deferred.Reminder)
	}
	done := core.ReactDone{SendID: d.sendID, Status: receipt.Status, Approval: d.approval, Journal: journal,
		Deferred: deferred}
	fields := r.summaryFields(facts.mode, facts.reaction, facts.remove, nil, moved, voieAuto)
	fields = demoSimulatedFields(r.activeSystem, append(fields, core.ReactDoneFields(done)...))
	return succeed(r.native, r.internal, objectOf(fields...), r.warnings,
		r.wantJSON, r.stdout, r.stderr)
}

// journal appends one line to the write journal (`_journaliser`) and answers its path. A journal that cannot be
// written is a warning: the database records the reaction.
func (r *reactRun) journal(kind, target, approval, reaction string) string {
	path := journalPathFor(r.native)
	line, err := core.SendJournalLine(nowISO(r.native), kind, target, approval, reaction)
	if err == nil {
		err = appendJournalLine(path, line)
	}
	if err != nil {
		r.warnings = append(r.warnings, r.native.rt.tr.T("msg.services_envoi.write_log_not_written",
			core.StringParam("erreur", err.Error())))
	}
	return path
}

// reactConnectorLabel names the connector in a failure (`LIBELLE`, or else the system of the channel).
func (r *reactRun) reactConnectorLabel(conn core.ConnectorRead, facts reactFacts) string {
	if label := conn.Capabilities().Label; label != "" {
		return label
	}
	return rowStringOf(facts.channel, "systeme")
}
