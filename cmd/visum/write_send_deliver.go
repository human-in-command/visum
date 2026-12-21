// The real send of the native `send`, once every guardrail let it through (ported from the second half of
// `cmd_envoyer` in `assistant/services_envoi.py`): the authorization of the pre-flight, the reservation, the one
// external write, then the release of the reservation after a failure that proves nothing left, or the uncertain line
// of the write journal after any other. A first message that creates its conversation is written by
// write_send_create.go. A write that went out is completed by write_send_complete.go. A connector
// without a write port, and an automatic send whose report would go to the notes chat of a connector Go does not
// write, are handed to Python before anything is reserved.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

// sendDelivery is what the write of one send names: the approval it rests on, its journal line, and its reservation.
type sendDelivery struct {
	approvalID *int64
	approval   string // `ref_parole`
	kind       string
	target     string
	reserved   store.SendReserved
	channelID  int64  // the conversation a first message created, 0 for the one of the channel
	chatRef    string // the reference the connector gave the conversation it created, "" otherwise
}

// deliver reserves the send, writes it once, and settles the reservation by the outcome of the write.
func (r *sendRun) deliver(ctx context.Context, c *sendCheck) int {
	writer := r.writer()
	if writer == nil {
		return r.python()
	}
	opener, opens := writer.(core.ConnectorChatOpener)
	creates := r.first != nil && r.first.pseudo
	if creates && !opens {
		return r.python()
	}
	plan, handOver, err := r.planReport(ctx, c)
	if err != nil {
		return r.failUsage(err.Error())
	}
	if handOver {
		return r.python()
	}
	tr := r.native.rt.tr
	authorization, err := r.authorize(c)
	if err != nil {
		return r.fail(err)
	}
	d := &sendDelivery{kind: core.SendJournalKind(c.target, c.groupFree)}
	if d.approvalID, d.approval, err = r.approvalTrace(ctx, c); err != nil {
		return r.failUsage(err.Error())
	}
	d.target = core.SendJournalTarget(c.target, r.channelName())
	if creates {
		d.target = r.first.names // the conversation has no name yet: the journal names its people
	}
	if d.reserved, err = r.native.db.ReserveSend(ctx, r.reservation(c, d.approvalID)); err != nil {
		return r.fail(err)
	}
	if creates {
		return r.deliverNew(ctx, opener, authorization, c, d, plan)
	}
	receipt, err := r.write(ctx, writer, authorization, c)
	if err == nil && r.first != nil {
		err = core.FirstSendHTTPFailure(r.connectorLabel(), receipt.Status, tr)
	} else if err == nil {
		err = core.SendHTTPFailure(r.connectorLabel(), receipt.Status, tr)
	}
	if err != nil {
		return r.writeFailed(ctx, c, d, err)
	}
	return r.complete(ctx, c, d, receipt, plan)
}

// writer is the write port of the send: the refusals of a trial database, or the connector's own; nil when the
// connector writes nothing natively.
func (r *sendRun) writer() core.ConnectorWrite {
	if r.source.Provider == demo.Name {
		return demo.NewWrites(r.native.rt.tr)
	}
	writer, _ := r.connector.(core.ConnectorWrite)
	return writer
}

// authorize issues the authorization of the one write from the pre-flight presented (`autorisation_envoi`).
func (r *sendRun) authorize(c *sendCheck) (core.WriteAuthorization, error) {
	write := core.AuthorizedWrite{Subject: r.source.Provider, Action: core.PreflightActionMessage,
		TargetRef: cmdRowString(r.target.Channel, "ref_externe")}
	if r.account != nil && r.account.Slug != "" {
		write.Subject = r.account.Slug
	}
	if c.target == core.TargetMail {
		write.Action, write.TargetRef = core.PreflightActionMail, core.WriteOwnerMailRef
	}
	var sealed *core.SealedPreflight
	if r.declared != nil {
		stored := sealedForSend(*r.declared, "")
		sealed = &stored
	}
	return core.AuthorizeWrite(sealed, write, nowISO(r.native), r.native.rt.tr)
}

// approvalTrace is the approval the send rests on (`parole_trace`): the owner's, or else the one behind the mandate,
// with the reference the journal and the answer give (`ref_parole`).
func (r *sendRun) approvalTrace(ctx context.Context, c *sendCheck) (*int64, string, error) {
	id := intField(r.target.Approval, "id")
	if id == nil && c.facts.Mandate != nil {
		id = c.facts.Mandate.ApprovalID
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
			id = nil // no approval row behind the id: the send names none, as `parole_trace` is then empty
		}
	}
	var mandateID int64
	if c.mode.MandateID != nil {
		mandateID = *c.mode.MandateID
	}
	return id, core.SendApprovalReference(label, c.autoWay, mandateID, r.declared.ID), nil
}

// reservation is the send to reserve, with the proposal a send by message, or a first message, creates.
func (r *sendRun) reservation(c *sendCheck, approvalID *int64) store.SendReservation {
	key, message := "id", "msg.services_envoi.auto_send_covered_by_mandate"
	if r.first != nil {
		key, message = "mandat", "msg.services_chat.auto_send_under_mandate"
	}
	covered := core.Param{Key: key}
	if c.mode.MandateID != nil {
		covered = core.IntParam(key, *c.mode.MandateID)
	}
	in := store.SendReservation{MessageID: intField(r.target.Message, "id"),
		ChannelID: cmdMustInt(r.target.Channel, "id"), AccountID: intField(r.target.Channel, "compte_id"),
		SpaceID: intField(r.target.Channel, "espace_id"), Recipients: c.facts.RecipientNames, Text: r.text,
		MarkedText: c.markedText, Mode: c.mode, AutoWay: c.autoWay, CoveredBy: r.native.rt.tr.T(message, covered),
		ApprovalID: approvalID, PreflightID: r.declared.ID, Now: nowISO(r.native), Translator: r.native.rt.tr}
	if r.target.Proposal != nil {
		id := cmdMustInt(r.target.Proposal, "id")
		in.ProposalID = &id
	}
	return in
}

// write is the one external call: a mail to the owner alone, or a message in the conversation, as plain text on a
// connector that sends no HTML.
func (r *sendRun) write(ctx context.Context, writer core.ConnectorWrite, authorization core.WriteAuthorization,
	c *sendCheck) (core.WriteReceipt, error) {
	if c.target == core.TargetMail {
		subject := r.v.text("objet")
		if subject == "" {
			subject = "Re: " + cmdRowString(r.target.Message, "objet")
		}
		return writer.SendOwnerMail(ctx, authorization, core.OwnerMailWrite{Subject: subject, Text: c.markedText})
	}
	message := core.ChatMessageWrite{ChatRef: cmdRowString(r.target.Channel, "ref_externe"), Body: c.markedText,
		Images: outgoingImages(c)}
	if c.html != nil {
		message.Body, message.HTML = *c.html, true
	}
	return writer.SendChat(ctx, authorization, message)
}

// writeFailed settles a failed write: released when nothing left, kept with an uncertain journal line otherwise.
func (r *sendRun) writeFailed(ctx context.Context, c *sendCheck, d *sendDelivery, cause error) int {
	if !core.WriteMayHaveLeft(cause) {
		var created *int64
		if d.reserved.ProposalCreated {
			created = &d.reserved.ProposalID
		}
		if err := r.native.db.ReleaseSend(ctx, d.reserved.SendID, created); err != nil {
			return r.failUsage(err.Error())
		}
		return r.fail(cause)
	}
	r.journal(d.kind+core.SendJournalUncertainSuffix, d.target, d.approval, c.markedText)
	if r.first != nil {
		return r.fail(core.UncertainFirstSendFailure(d.reserved.SendID, r.first.names, cause, r.native.rt.tr))
	}
	return r.fail(core.UncertainSendFailure(d.reserved.SendID, cause, r.native.rt.tr))
}

// journal appends one line to the write journal (`_journaliser`) and answers its path. A journal that cannot be
// written is a warning: the database records the send.
func (r *sendRun) journal(kind, target, approval, text string) string {
	path, warning := appendWriteJournal(r.native, nowISO(r.native), kind, target, approval, text)
	if warning != "" {
		r.warnings = append(r.warnings, warning)
	}
	return path
}

// appendWriteJournal appends one line, dated at, to the write journal (`_journaliser`): its path, and the warning of a
// journal that cannot be written ("" when it was).
func appendWriteJournal(native nativeRead, at, kind, target, approval, text string) (string, string) {
	path := writesLogPath()
	line, err := core.SendJournalLine(at, kind, target, approval, text)
	if err == nil {
		err = appendJournalLine(path, line)
	}
	if err != nil {
		return path, native.rt.tr.T("msg.services_envoi.write_log_not_written", core.StringParam("erreur", err.Error()))
	}
	return path, ""
}

// appendJournalLine appends a line to the journal, its folder created first.
func appendJournalLine(path, line string) (err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // the journal path is the user's own
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	_, err = f.WriteString(line)
	return err
}

// writesLogPath is the write journal (`_chemin_journal`): ASSISTANT_ECRITURES_LOG, or the one of the state folder.
func writesLogPath() string {
	if path := os.Getenv("ASSISTANT_ECRITURES_LOG"); path != "" {
		return path
	}
	return core.WritesLogPath(core.GoSystem(runtime.GOOS), environMap(), platform.HomeDir())
}

// channelName is how the answer and the journal name the conversation: its title, or else its reference.
func (r *sendRun) channelName() string {
	if title := cmdRowString(r.target.Channel, "titre"); title != "" {
		return title
	}
	return cmdRowString(r.target.Channel, "ref_externe")
}

// connectorLabel names the connector in a failure (`LIBELLE`, or else the system of the channel).
func (r *sendRun) connectorLabel() string {
	if label := r.connector.Capabilities().Label; label != "" {
		return label
	}
	return cmdRowString(r.target.Channel, "systeme")
}
