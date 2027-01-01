package main

import (
	"context"
	"errors"
	"io"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func preflightApproveDecl() verbDecl {
	return verbDecl{
		internal: "preflight approuver", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options:     []optDecl{approvalOptionAs(true, "arg.preflight approve.approval")},
			positionals: []posDecl{{name: "reference", required: true, help: "arg.preflight approve.reference"}},
		},
		native: preflightApproveVerb,
	}
}

func preflightApproveVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	facts, code, ok := lookupPreflightFacts(ctx, native, internal, v.pos(0), wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	stored, _, contextOK := core.ParseConfirmContext(facts.Context)
	if !contextOK {
		return unconfirmablePreflight(native, internal, facts.ID, wantJSON, stdout, stderr)
	}
	tr := native.rt.tr
	reference := core.PreflightReference(facts.ID)
	recorded, _ := core.RecordedYesOf(stored)
	_, standing, err := native.db.ApprovalByID(ctx, recorded.ApprovalID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if err := core.CheckOwnerYesTarget(core.YesTarget{Reference: reference, Action: facts.Action, State: facts.State,
		ExpiresAt: facts.ExpiresAt, SendID: facts.SendID, TextSeal: facts.TextSeal, Now: nowISO(native)},
		recorded, standing, tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	toShow, err := calendarToShow(ctx, native, facts, facts.ConfirmedText)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if code, ok := refuseUnawaitedAnswer(native, v, internal, facts.ConfirmedAt, wantJSON, stdout, stderr); !ok {
		return code
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	if code, ok := refuseYesApproval(native, internal, approval.ID, facts.ConfirmedAt, wantJSON, stdout, stderr); !ok {
		return code
	}
	next, err := core.PythonJSON(core.ObjectValue(core.WithRecordedYes(stored,
		core.RecordedYes{ApprovalID: approval.ID, Seal: facts.TextSeal, At: nowISO(native)})))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	done, err := native.db.RecordPreflightYes(ctx, facts.ID, facts.TextSeal, facts.Context, next)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if !done {
		return writeAppFailure(native, internal, &core.AppError{Code: "etat_conflit", //nolint:misspell // internal error code
			Reason: tr.T("msg.services_agenda.yes_not_stored", core.StringParam("ref", reference))},
			wantJSON, stdout, stderr)
	}
	return succeed(native, internal, objectOf(
		fld("reference", core.StringValue(reference)),
		fld("etat", core.StringValue(facts.State)),   //nolint:misspell // internal key, translated at the boundary
		fld("parole_id", core.IntValue(approval.ID)), //nolint:misspell // internal key, translated at the boundary
		fld("a_montrer", toShow),
		fld("suite", core.StringValue(tr.M("msg.services_agenda.next_write_approved", core.StringParam("ref", reference)))), //nolint:misspell // internal key, translated at the boundary
	), nil, wantJSON, stdout, stderr)
}

func refuseUnawaitedAnswer(native nativeRead, v *leafValues, internal, confirmedAt string, wantJSON bool,
	stdout, stderr io.Writer) (int, bool) {
	plan, err := core.PlanApproval(native.conf.Opt("approval", "verify"), native.conf.Opt("notification", "mode"),
		textOptPtr(v, "parole"), native.rt.tr) //nolint:misspell // internal dest name
	if err != nil || plan.Step != core.ApprovalDeclare {
		return 0, true
	}
	if err := core.CheckAnswerAwaited(confirmedAt, nowISO(native), native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr), false
	}
	return 0, true
}

func refuseYesApproval(native nativeRead, internal string, approvalID int64, confirmedAt string,
	wantJSON bool, stdout, stderr io.Writer) (int, bool) {
	record, found, err := native.db.ApprovalByID(context.Background(), approvalID)
	if err != nil || !found {
		return failUsage(native, internal, "the approval of the yes is not stored", wantJSON, stdout, stderr), false
	}
	row := record.Row()
	if row.IsDeclared() {
		return 0, true
	}
	thread, err := ownerThreadText(native)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr), false
	}
	refusals := core.OwnerYesApprovalRefusals(row, thread, confirmedAt, native.rt.tr)
	if len(refusals) == 0 {
		return 0, true
	}
	if native.db.Reach() != nil {
		return writeAppFailure(native, internal, core.ScopedApprovalRefusal(scopedStep(row), native.rt.tr),
			wantJSON, stdout, stderr), false
	}
	return writeAppFailure(native, internal, core.NewRefusals(refusals...), wantJSON, stdout, stderr), false
}

func calendarToShow(ctx context.Context, native nativeRead, facts store.PreflightFacts,
	sealed string) (core.Value, error) {
	write, ok := core.ReadCalendarText(sealed)
	if !ok {
		return core.NullValue(), nil
	}
	var event *core.CalendarSummaryEvent
	if facts.EventID != nil {
		ev, err := native.db.AgendaEventByRef(ctx, strconv.FormatInt(*facts.EventID, 10))
		if err != nil && !errors.Is(err, store.ErrEventNotFound) {
			return core.Value{}, err
		}
		if err == nil && ev.Ref == write.EventRef {
			event = &core.CalendarSummaryEvent{Subject: ev.Subject, Start: ev.StartISO, End: ev.EndISO, AllDay: ev.AllDay}
		}
	}
	names := map[string]string{}
	for _, invitee := range write.Fields.Invitees {
		detail, err := native.db.ResolveMailRecipient(ctx, invitee.Address, native.rt.tr)
		if err == nil {
			names[invitee.Address] = detail.Name
		}
	}
	return stringListValue(core.CalendarSummary(write, event, names, native.rt.loc, native.rt.tr)), nil
}

func (c *agendaWriteCall) recordedYes(ctx context.Context) (store.ApprovalRecord, bool, string, error) {
	facts, err := c.preflightFacts(ctx)
	if err != nil || facts.ID == 0 {
		return store.ApprovalRecord{}, false, "", err
	}
	reference := core.PreflightReference(facts.ID)
	stored, _, ok := core.ParseConfirmContext(facts.Context)
	yes, recorded := core.RecordedYesOf(stored)
	if !ok || !recorded || facts.Action != core.PreflightActionAgenda || !yes.Covers(c.sha) {
		return store.ApprovalRecord{}, false, reference, nil
	}
	record, found, err := c.native.db.ApprovalByID(ctx, yes.ApprovalID)
	return record, found, reference, err
}
