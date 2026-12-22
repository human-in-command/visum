// The report of an automatic send to the owner (ported from the end of `cmd_envoyer` in
// `assistant/services_envoi.py` and `compte_rendu` of `assistant/notification.py`): after the send is recorded, the
// report goes to the owner's bridge thread, or to the self-notes chat outside bridge mode, and the `compte_rendu` link
// takes the send out of the sends still to report. A report that does not go is a warning, never a failure of the
// send: it stays in `report deliveries`. A broken configuration fails the command, as in Python.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"context"
	"errors"
	"strconv"

	"github.com/human-in-command/visum/internal/connectors/bridge"
	"github.com/human-in-command/visum/internal/core"
)

// reportUndelivered is a report the channel did not take (`ErreurExterne`): a warning, not a failure.
type reportUndelivered struct{ reason string }

func (e reportUndelivered) Error() string { return e.reason }

// bridgeFailedCode is the catalogue code of a bridge that failed to answer.
const bridgeFailedCode = "pont_echec"

// postReport sends the report of the send and records where it went, or why it did not.
func (r *sendRun) postReport(ctx context.Context, c *sendCheck, sendID int64, report *core.SendReport) error {
	tr := r.native.rt.tr
	var mandateID int64
	if c.mode.MandateID != nil {
		mandateID = *c.mode.MandateID
	}
	answered := cmdRowString(r.target.Message, "corps_texte")
	if answered == "" {
		answered = cmdRowString(r.target.Message, "objet")
	}
	if r.first != nil {
		answered = tr.T("msg.services_chat.first_message_no_origin")
	}
	text := core.ComposeSendReport(core.SendReportText{SendID: sendID, MandateID: mandateID,
		MandateTitle: c.facts.MandateTitle, Channel: r.channelName(), Recipients: c.facts.RecipientNames,
		Answered: answered, Sent: c.markedText, At: r.native.now, Location: r.native.rt.loc}, tr)
	prefix := r.ownerCardPrefix(ctx)
	summary, notSent := core.SendReportSummary(sendID, tr), "msg.services_envoi.report_not_sent"
	if r.first != nil {
		summary, notSent = core.FirstSendReportSummary(sendID, tr), "msg.services_chat.report_not_sent"
	}
	text, summary = prefix+text, prefix+summary
	if r.reportRelayed() {
		report.Relay = true
		report.Text = core.ReportRelayText(text)
		return nil
	}
	sent, err := r.deliverOwnerReport(ctx, text, summary)
	var undelivered reportUndelivered
	if errors.As(err, &undelivered) {
		report.Error = undelivered.reason
		r.warnings = append(r.warnings, tr.M(notSent,
			core.StringParam("erreur", undelivered.reason)))
		return nil
	}
	if err != nil {
		return err
	}
	report.Sent = &sent
	_, err = r.native.db.Link(ctx, "envoi", sendID, "bridge", "compte_rendu", sent.LinkValue(), "")
	return err
}

// ownerCardPrefix names the agent on a card of the owner's thread when the call presents a key with a wake-up
// subscription (visum#433), in open mode too: several agents then write in the same thread. Empty otherwise, and when
// the key or its label cannot be read: the send has left, and a report without its label is better than a send that
// reads as failed.
func (r *sendRun) ownerCardPrefix(ctx context.Context) string {
	caller, err := claimCallerOf(ctx, r.native, r.v.globals)
	if err != nil || caller.KeyID == core.MainWakeupKey {
		return ""
	}
	label, err := r.native.db.SubscribedKeyLabel(ctx, caller.KeyID)
	if err != nil {
		return ""
	}
	return core.KeyCardPrefix(label)
}

// deliverOwnerReport is deliverReport. The report is the code's own notice to the owner, not a write of the key: for
// a key with a reach it runs on the whole database, or the notes chat, out of its reach, would never get it. The send
// has left: whatever fails here leaves it sent, and tells the key nothing of what is out of its reach (#794).
func (r *sendRun) deliverOwnerReport(ctx context.Context, text, summary string) (core.SentReport, error) {
	if r.native.db.Reach() == nil {
		return r.deliverReport(ctx, text, summary)
	}
	var sent core.SentReport
	warnings := len(r.warnings)
	err := r.native.db.OwnerNotice(ctx, func() (err error) {
		sent, err = r.deliverReport(ctx, text, summary)
		return err
	})
	r.warnings = r.warnings[:warnings]
	if err != nil {
		return core.SentReport{}, reportUndelivered{r.native.rt.tr.T("msg.notification.scoped_not_sent")}
	}
	return sent, nil
}

// reportRelayed says the report goes to the agent, which is the case in command and none modes: no chat is tried, so
// nothing fails. A mode that does not resolve is not relayed: its refusal keeps the report as undelivered.
func (r *sendRun) reportRelayed() bool {
	mode, err := core.ConfiguredNotificationMode(r.native.conf, r.native.rt.tr)
	return err == nil && core.ReportDestinationOf(mode) == core.ReportToAgent
}

// deliverReport posts the report over the bridge, in the owner's thread, or writes it in the notes chat.
func (r *sendRun) deliverReport(ctx context.Context, text, summary string) (core.SentReport, error) {
	mode, err := core.ConfiguredNotificationMode(r.native.conf, r.native.rt.tr)
	if err != nil {
		return core.SentReport{}, reportUndelivered{err.Error()}
	}
	if mode != "bridge" {
		notes := notesWriter{native: r.native, warn: func(w string) { r.warnings = append(r.warnings, w) }}
		res, err := notes.SendNotes(ctx, text, summary)
		if err != nil {
			var connErr *core.ConnectorError
			if errors.As(err, &connErr) {
				return core.SentReport{}, reportUndelivered{r.native.rt.tr.T("msg.notification.not_sent",
					core.StringParam("erreur", connErr.Reason))}
			}
			return core.SentReport{}, err
		}
		if !res.OK {
			return core.SentReport{}, reportUndelivered{res.Reason}
		}
		return core.SentReport{NotesSendID: res.SendID}, nil
	}
	owner, err := bridgeSetting(r.native, "owner_channel")
	if err != nil {
		return core.SentReport{}, err
	}
	thread, err := strconv.ParseInt(owner, 10, 64)
	if err != nil {
		return core.SentReport{}, &core.AppError{Code: "config_invalide",
			Reason: "setting [bridge] owner_channel: integer expected"}
	}
	posted, err := bridge.New(r.native.conf, nil).Post(ctx, owner, text, bridge.PostOptions{Summary: summary})
	var failure *core.AppError
	if errors.As(err, &failure) && failure.Code == bridgeFailedCode {
		return core.SentReport{}, reportUndelivered{failure.Reason}
	}
	if err != nil {
		return core.SentReport{}, err
	}
	return core.SentReport{Bridge: true, Thread: thread, ThreadRef: owner, Message: posted.MessageID}, nil
}
