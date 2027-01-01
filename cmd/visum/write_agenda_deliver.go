//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"cmp"
	"context"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

const meetingDetailRunes = 120

type agendaDelivery struct {
	flow     core.CalendarWriteFlow
	summary  core.OrderedObject
	approval string
	shown    string
	sendID   int64
}

func (c *agendaWriteCall) deliver(ctx context.Context, flow core.CalendarWriteFlow, summary core.OrderedObject) int {
	tr := c.native.rt.tr
	writer, code, done := c.openCalendarWriter()
	if done {
		return code
	}
	authorization, err := c.authorizeCalendarWrite(flow.Preflight)
	if err != nil {
		return c.fail(err)
	}
	d := &agendaDelivery{flow: flow, summary: summary}
	approvalID, approval, shown, err := c.calendarApprovalTrace(ctx, flow)
	if err != nil {
		return c.fail(err)
	}
	d.approval, d.shown = approval, shown
	if d.sendID, err = c.native.db.ReserveAgendaSend(ctx, c.agendaReservation(flow, approvalID)); err != nil {
		return c.fail(err)
	}
	receipt, err := writer.WriteCalendar(ctx, authorization, c.write)
	if err == nil {
		err = core.CalendarHTTPFailure(c.providerLabel(writer), receipt.Status, tr)
	}
	if err != nil {
		return c.calendarWriteFailed(ctx, d, err)
	}
	return c.completeCalendarWrite(ctx, d, receipt)
}

// Opened before anything is reserved.
func (c *agendaWriteCall) openCalendarWriter() (calendarWriter, int, bool) {
	if c.trial && c.provider == demo.Name {
		return struct {
			*demo.Connector
			demo.Writes
		}{&demo.Connector{}, demo.NewWrites(c.native.rt.tr)}, 0, false
	}
	conn, err := openNamedConnector(c.native, c.provider, c.accountCfg)
	if err != nil {
		return nil, c.fail(err), true
	}
	writer, ok := conn.(calendarWriter)
	if !ok {
		return nil, c.fail(agendaCalendarRefusal(c.native, conn)), true
	}
	return writer, 0, false
}

type calendarWriter interface {
	core.ConnectorRead
	core.ConnectorCalendarWrite
}

func (c *agendaWriteCall) providerLabel(writer calendarWriter) string {
	return cmp.Or(writer.Capabilities().Label, c.provider)
}

// The authorization covers this one write, from the pre-flight presented.
func (c *agendaWriteCall) authorizeCalendarWrite(sealed *core.SealedPreflight) (core.WriteAuthorization, error) {
	subject := c.provider
	if c.accountCfg != nil && c.accountCfg.Slug != "" {
		subject = c.accountCfg.Slug
	}
	return core.AuthorizeWrite(sealed, core.AuthorizedWrite{Subject: subject, Action: core.PreflightActionAgenda,
		TargetRef: core.WriteCalendarRef(c.write.EventRef)}, nowISO(c.native), c.native.rt.tr)
}

func (c *agendaWriteCall) calendarApprovalTrace(ctx context.Context,
	flow core.CalendarWriteFlow) (id *int64, text, shown string, err error) {
	if c.approvalID != 0 {
		id = &c.approvalID
	} else if flow.Action.Mandate != nil {
		id = flow.Action.Mandate.ApprovalID
	}
	label := ""
	if id != nil {
		record, found, err := c.native.db.ApprovalByID(ctx, *id)
		if err != nil {
			return nil, "", "", err
		}
		if found {
			label = core.ApprovalLabel(record.Row(), c.native.rt.tr)
		} else {
			id = nil
		}
	}
	var mandateID int64
	if flow.Action.Mode.MandateID != nil {
		mandateID = *flow.Action.Mode.MandateID
	}
	text = core.SendApprovalReference(label, c.autoWay(flow), mandateID, flow.Preflight.ID)
	return id, text, shownApproval(c.native, text, label), nil
}

func (c *agendaWriteCall) autoWay(flow core.CalendarWriteFlow) bool {
	return flow.Action.Mode.Send == core.SendAuto && !flow.Action.AutoSuspended && !flow.Action.Approval.Present
}

func (c *agendaWriteCall) agendaReservation(flow core.CalendarWriteFlow, approvalID *int64) store.AgendaReservation {
	return store.AgendaReservation{EventID: c.eventID(), ChannelID: c.channel.ID, AccountID: c.channel.AccountID,
		SpaceID: c.channel.SpaceID, Operation: c.op, Key: c.reservationKey, Text: c.canonical, Mode: flow.Action.Mode,
		AutoWay: c.autoWay(flow), ApprovalID: approvalID, PreflightID: flow.Preflight.ID, Now: nowISO(c.native),
		Location: c.native.rt.loc, Translator: c.native.rt.tr}
}

func (c *agendaWriteCall) eventID() *int64 {
	if c.event == nil {
		return nil
	}
	return &c.event.ID
}

// Released only when nothing left; otherwise kept, with an uncertain journal line.
func (c *agendaWriteCall) calendarWriteFailed(ctx context.Context, d *agendaDelivery, cause error) int {
	if !core.WriteMayHaveLeft(cause) {
		if err := c.native.db.ReleaseSend(ctx, d.sendID, nil); err != nil {
			return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr)
		}
		return c.fail(cause)
	}
	c.journal(core.CalendarJournalKind(c.op)+core.SendJournalUncertainSuffix, d.approval)
	return c.fail(core.UncertainCalendarFailure(d.sendID, cause, c.native.rt.tr))
}

// A journal that cannot be written is only a warning.
func (c *agendaWriteCall) journal(kind, approval string) string {
	path := journalPathFor(c.native)
	line, err := core.SendJournalLine(nowISO(c.native), kind, core.CalendarJournalTarget(c.op, c.eventID()),
		approval, c.canonical)
	if err == nil {
		err = appendJournalLine(path, line)
	}
	if err != nil {
		c.warnings = append(c.warnings, c.native.rt.tr.T("msg.services_envoi.write_log_not_written",
			core.StringParam("erreur", err.Error())))
	}
	return path
}

// The journal line comes first.
func (c *agendaWriteCall) completeCalendarWrite(ctx context.Context, d *agendaDelivery,
	receipt core.CalendarReceipt) int {
	tr := c.native.rt.tr
	done := core.CalendarDone{Operation: c.op, SendID: d.sendID, Status: receipt.Status, Approval: d.shown,
		Journal:     c.journal(demoJournalKind(c.provider, core.CalendarJournalKind(c.op)), d.approval),
		MeetingLink: receipt.MeetingLink}
	simulated := ""
	if c.trial && demo.IsSimulated(receipt.EventRef) {
		simulated = receipt.EventRef
	} else if c.op == core.CalendarCreate || c.op == core.CalendarMeeting {
		done.CreatedRef = receipt.EventRef
	}
	owed, err := c.native.db.CompleteAgendaSend(ctx, store.AgendaCompletion{SendID: d.sendID,
		PreflightID: d.flow.Preflight.ID, Operation: c.op, EventID: c.eventID(), CreatedRef: done.CreatedRef,
		Simulated: simulated,
		TargetRef: c.write.EventRef, Status: receipt.Status, Answer: c.answer, Fields: c.fields,
		ApprovalID: c.approvalID, By: cmp.Or(c.v.globals.actor, "assistant"), Now: nowISO(c.native), Translator: tr})
	if err != nil {
		return c.fail(core.DeliveredNotRecorded(d.sendID, err, tr))
	}
	if done.Deferred = owed; owed != nil {
		c.warnings = append(c.warnings, owed.Reminder)
	}
	switch {
	case simulated != "" && (c.op == core.CalendarCreate || c.op == core.CalendarMeeting):
		c.storeMeeting(ctx, receipt.Event)
	case simulated != "":
	case c.op == core.CalendarMeeting:
		done.Next = c.storeMeeting(ctx, receipt.Event)
	case c.op == core.CalendarCreate:
		done.Next = tr.M("msg.services_agenda.block_next")
	}
	core.AddCalendarDone(&d.summary, done)
	if simulated != "" {
		d.summary.Set("suite", core.StringValue(tr.T("msg.demo.calendar_updated")))
		d.summary.Set(simulatedKey, core.BoolValue(true))
		d.summary.Set(simulationNoteMark, core.NullValue())
	}
	return succeed(c.native, c.internal, core.ObjectValue(d.summary), c.warnings, c.wantJSON, c.stdout, c.stderr)
}

// A failure undoes nothing: the meeting exists, and the collection will bring it.
func (c *agendaWriteCall) storeMeeting(ctx context.Context, event *core.SourceEvent) string {
	tr := c.native.rt.tr
	if event == nil {
		return tr.T("msg.services_agenda.meeting_later")
	}
	_, err := c.native.db.ImportEventsOnDemand(ctx, []core.SourceEvent{*event}, store.IngestOptions{
		System: c.channel.System, AccountID: c.channel.AccountID, SpaceID: c.channel.SpaceID, Now: nowISO(c.native),
		Location: c.native.rt.loc, Translator: tr}, c.native.rt.loc)
	if err != nil {
		detail := err.Error()
		if utf8.RuneCountInString(detail) > meetingDetailRunes {
			detail = string([]rune(detail)[:meetingDetailRunes])
		}
		c.warnings = append(c.warnings, tr.T("msg.services_agenda.meeting_not_saved",
			core.StringParam("type", "Exception"), core.StringParam("detail", detail)))
		return tr.T("msg.services_agenda.meeting_later")
	}
	return tr.M("msg.services_agenda.meeting_saved")
}
