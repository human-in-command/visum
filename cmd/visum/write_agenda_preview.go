package main

import (
	"context"
	"errors"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/caldav"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// A dry run records nothing; a real write records the approval even when another guardrail refuses.
func (c *agendaWriteCall) checkApproval(ctx context.Context, mode core.SendMode,
	autoSuspended bool) (core.ApprovalEvidence, []core.Refusal, string, error) {
	record, standing, reference, err := c.recordedYes(ctx)
	if err != nil {
		return core.ApprovalEvidence{}, nil, reference, err
	}
	from, ignored := core.CalendarApprovalSource(mode.Send, autoSuspended, standing, c.v.has("parole")) //nolint:misspell // internal dest name
	if ignored {
		c.warnings = append(c.warnings, c.native.rt.tr.T("msg.services_agenda.yes_option_ignored"))
	}
	switch from {
	case core.CalendarApprovalRecorded:
		c.approvalID = record.ID
		return core.ApprovalEvidence{Present: true, CheckStatus: record.CheckStatus, Source: record.Source},
			nil, reference, nil
	case core.CalendarApprovalOption:
		evidence, refusals, err := c.optionApproval(ctx)
		return evidence, refusals, reference, err
	case core.CalendarNoApproval:
	}
	return core.ApprovalEvidence{}, nil, reference, nil
}

func (c *agendaWriteCall) optionApproval(ctx context.Context) (core.ApprovalEvidence, []core.Refusal, error) {
	tr := c.native.rt.tr
	plan, err := core.PlanApproval(c.native.conf.Opt("approval", "verify"),
		c.native.conf.Opt("notification", "mode"), textOptPtr(c.v, "parole"), tr) //nolint:misspell // internal dest name
	if err != nil {
		return refusedApproval(err)
	}
	var rec store.ApprovalRecord
	switch plan.Step {
	case core.ApprovalDeclare:
		if c.dryRun {
			if err = c.native.db.RequireDesignated(ctx, plan.Text); err != nil {
				return refusedApproval(err)
			}
		} else {
			if c.approvalID, err = c.native.db.DeclareApproval(ctx, plan.Text); err != nil {
				return refusedApproval(err)
			}
		}
		return core.ApprovalEvidence{
			Present: true, CheckStatus: core.ApprovalStatusUnverified, Source: core.ApprovalSourceDeclared,
		}, nil, nil
	case core.ApprovalCheckNotes:
		rec, err = c.checkNotesApproval(ctx, plan.NotesID)
	case core.ApprovalAskBridge:
		if c.dryRun {
			rec, err = checkBridgeApprovalDryRun(ctx, c.native, plan.Thread, plan.Message)
		} else if rec, err = bridgeApproval(c.native, plan.Thread, plan.Message); err == nil {
			c.approvalID = rec.ID
		}
	}
	if err != nil {
		return refusedApproval(err)
	}
	return core.ApprovalEvidence{Present: true, CheckStatus: rec.CheckStatus, Source: rec.Source}, nil, nil
}

func (c *agendaWriteCall) checkNotesApproval(ctx context.Context, notesID string) (store.ApprovalRecord, error) {
	tr := c.native.rt.tr
	if c.dryRun {
		return c.native.db.CheckNotesApprovalDryRun(ctx, notesID, tr)
	}
	id, err := c.native.db.CheckNotesApproval(ctx, notesID, nowISO(c.native), tr)
	if err != nil {
		return store.ApprovalRecord{}, err
	}
	c.approvalID = id
	rec, _, err := c.native.db.ApprovalByID(ctx, id)
	return rec, err
}

func refusedApproval(err error) (core.ApprovalEvidence, []core.Refusal, error) {
	var refErr *core.RefusalsError
	if errors.As(err, &refErr) {
		return core.ApprovalEvidence{}, refErr.Refusals, nil
	}
	return core.ApprovalEvidence{}, nil, err
}

func checkBridgeApprovalDryRun(ctx context.Context, native nativeRead, thread, message int64) (store.ApprovalRecord, error) {
	if core.ApprovalControlFor(native.db.Reach() != nil, core.ApprovalAskBridge) == core.ControlScopedBridge {
		return scopedBridgeApproval(ctx, native, thread, message, true)
	}
	owner, err := bridgeSetting(native, "owner_channel")
	if err != nil {
		return store.ApprovalRecord{}, err
	}
	tr := native.rt.tr
	warning, outside := core.OutsideOwnerThreadWarning(thread, owner, tr)
	if outside {
		native.gateWarnings.add(warning)
	}
	record, err := native.db.CheckBridgeApprovalDryRun(ctx, store.BridgeApprovalRequest{
		Thread: thread, Message: message, Now: nowISO(native), RequireChannel: outside,
		ExpectedAuthor: func() (string, error) { return bridgeSetting(native, "owner_author") },
		Read:           readBridgeApproval(native, thread, message),
		ReadMessage:    readBridgeReply(native, thread),
	})
	if err != nil {
		return store.ApprovalRecord{}, err
	}
	if record.CheckStatus == core.ApprovalStatusVerified {
		return record, native.db.CheckCitedApproval(ctx, record, nowISO(native), tr)
	}
	expected, err := bridgeSetting(native, "owner_author")
	if err != nil {
		return store.ApprovalRecord{}, err
	}
	author := ""
	if record.Author != nil {
		author = *record.Author
	}
	if refusal := core.BridgeApprovalRefusal(core.ApprovalCheck{Status: record.CheckStatus, Author: author},
		thread, message, expected, tr); refusal != nil {
		return store.ApprovalRecord{}, refusal
	}
	return record, nil
}

func (c *agendaWriteCall) buildPreview() (core.CalendarRequestPreview, int, bool) {
	tr := c.native.rt.tr
	var preview core.CalendarRequestPreview
	var err error
	switch {
	case c.trial && c.provider == demo.Name:
		preview = core.CalendarRequestPreview{Method: "SIMULATED", Path: demo.Name}
	case c.trial:
		err = trialNoCalendar(tr)
	case c.provider == m365.Name:
		preview, err = m365.PreviewCalendarRequest(c.write, c.native.rt.loc, tr)
	case c.provider == gmail.Name:
		preview, err = gmail.PreviewCalendarRequest(c.write, c.native.rt.loc, tr)
	case c.provider == caldav.Name:
		preview, err = caldav.PreviewCalendarRequest(c.write, c.native.rt.loc, tr)
	default:
		err = core.CalendarCapabilityMissing(c.provider, "requete_agenda", tr) //nolint:misspell // catalogue key
	}
	if err != nil {
		return core.CalendarRequestPreview{}, c.fail(err), false
	}
	return preview, 0, true
}

func (c *agendaWriteCall) summary(mode core.SendMode, action core.ActionRequest,
	commitment core.CalendarCommitment, preview core.CalendarRequestPreview, alerts []core.PreflightAlert,
	refusals []core.Refusal, committed, lifted []core.AgendaOverlap) core.OrderedObject {
	tr := c.native.rt.tr
	voieAuto := mode.Send == core.SendAuto && !action.AutoSuspended && !action.Approval.Present
	pathWay := "valide" //nolint:misspell // internal value, translated at the boundary
	if voieAuto {
		pathWay = "auto"
	}
	evVal := core.NullValue()
	if c.event != nil {
		evVal = eventBrief(c.native, *c.event, false)
	}
	refusalVals := make([]core.Value, len(refusals))
	for i, r := range refusals {
		refusalVals[i] = calendarRefusalValue(r)
	}
	preflightText := strings.TrimSpace(c.v.text("preflight"))
	if preflightText == "" {
		preflightText = tr.M("msg.services_agenda.preflight_absent_display")
	}
	obj := core.NewOrderedObject(
		fld("autorise", core.BoolValue(len(refusals) == 0)),   //nolint:misspell // internal key, translated at the boundary
		fld("simule", core.BoolValue(c.dryRun)),               //nolint:misspell // internal key, translated at the boundary
		fld("operation", core.StringValue(c.op)),              //nolint:misspell // internal key, translated at the boundary
		fld("mode", core.StringValue(mode.Send)),              //nolint:misspell // internal key, translated at the boundary
		fld("voie", core.StringValue(pathWay)),                //nolint:misspell // internal key, translated at the boundary
		fld("evenement", evVal),                               //nolint:misspell // internal key, translated at the boundary
		fld("appel_prevu", preview.Value()),                   //nolint:misspell // internal key, translated at the boundary
		fld("texte_canonique", core.StringValue(c.canonical)), //nolint:misspell // internal key, translated at the boundary
		fld("engagement", objectOf(fld("requis", core.StringValue(commitment.Required)), fld("raison", core.StringValue(commitment.Reason)))), //nolint:misspell // internal keys, translated at the boundary
		fld("refus", core.ListValue(refusalVals)),                  //nolint:misspell // internal key, translated at the boundary
		fld("alertes", core.PreflightAlertsOutputValue(alerts)),    //nolint:misspell // internal key, translated at the boundary
		fld("explication_mode", stringListValue(mode.Explanation)), //nolint:misspell // internal key, translated at the boundary
		fld("conflits_engages", overlapSubjectList(committed)),     //nolint:misspell // internal key, translated at the boundary
		fld("conflits_leves", overlapSubjectList(lifted)),          //nolint:misspell // internal key, translated at the boundary
		fld("preflight", core.StringValue(preflightText)),
	)
	if c.meeting != nil {
		obj.Set("reunion", core.AgendaMeetingRenderValue(c.fields, c.meeting.names, c.ownerDomains, c.native.rt.loc, tr)) //nolint:misspell // internal key, translated at the boundary
	}
	return obj
}

func calendarRefusalValue(r core.Refusal) core.Value {
	rule := core.NullValue()
	if r.Rule != "" {
		rule = core.StringValue(r.Rule)
	}
	fields := []core.Field{
		{Key: "code", Value: core.StringValue(core.PublicCode(r.Code))},
		{Key: "raison", Value: core.StringValue(r.Reason)}, //nolint:misspell // internal key, translated at the boundary
		{Key: "regle", Value: rule},                        //nolint:misspell // internal key, translated at the boundary
	}
	if r.RuleFirst {
		fields[1], fields[2] = fields[2], fields[1]
	}
	return core.ObjectValue(core.NewOrderedObject(fields...))
}

func overlapSubjectList(overlaps []core.AgendaOverlap) core.Value {
	items := make([]core.Value, len(overlaps))
	for i, o := range overlaps {
		items[i] = nullableTextValue(o.Event.Subject)
	}
	return core.ListValue(items)
}
