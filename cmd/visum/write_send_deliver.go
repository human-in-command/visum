// A send is reserved, then written once. The reservation is released only after a failure that proves
// nothing left; after any other, the write journal keeps an uncertain line.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type sendDelivery struct {
	approvalID *int64
	approval   string
	shown      string
	kind       string
	target     string
	reserved   store.SendReserved
	journal    string
	channelID  int64  // the conversation a first message created, 0 for the one of the channel
	chatRef    string // the reference the connector gave the conversation it created, "" otherwise
}

func (r *sendRun) deliver(ctx context.Context, c *sendCheck) int {
	tr := r.native.rt.tr
	writer := r.writer()
	if writer == nil {
		return r.fail(capabilityMissingError(tr, r.connector.Capabilities().Source, ""))
	}
	opener, opens := writer.(core.ConnectorChatOpener)
	creates := r.first != nil && r.first.pseudo
	if creates && !opens {
		return r.fail(capabilityMissingError(tr, r.connector.Capabilities().Source, ""))
	}
	plan, err := r.planReport(ctx, c)
	if err != nil {
		return r.fail(err)
	}
	authorization, err := r.authorize(c)
	if err != nil {
		return r.fail(err)
	}
	d := &sendDelivery{kind: demoJournalKind(r.source.Provider,
		core.SendJournalKind(r.source.Provider, c.target, c.groupFree))}
	if d.approvalID, d.approval, d.shown, err = r.approvalTrace(ctx, c); err != nil {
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
	r.journalAccepted(c, d)
	return r.complete(ctx, c, d, receipt, plan)
}

// nil when the connector writes nothing natively; a trial database gets simulated writes.
func (r *sendRun) writer() core.ConnectorWrite {
	if r.source.Provider == demo.Name {
		return demo.NewWrites(r.native.rt.tr)
	}
	writer, _ := r.connector.(core.ConnectorWrite)
	return writer
}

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

// The owner's approval, or else the one behind the mandate.
func (r *sendRun) approvalTrace(ctx context.Context, c *sendCheck) (id *int64, text, shown string, err error) {
	id = intField(r.target.Approval, "id")
	if id == nil && c.facts.Mandate != nil {
		id = c.facts.Mandate.ApprovalID
	}
	label := ""
	if id != nil {
		record, found, err := r.native.db.ApprovalByID(ctx, *id)
		if err != nil {
			return nil, "", "", err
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
	text = core.SendApprovalReference(label, c.autoWay, mandateID, r.declared.ID)
	return id, text, shownApproval(r.native, text, label), nil
}

func shownApproval(native nativeRead, text string, labels ...string) string {
	if native.db.Reach() == nil {
		return text
	}
	return core.ApprovalKinds(text, labels...)
}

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
		MarkedText: c.markedText, Mode: c.mode, AutoWay: c.autoWay,
		CapCheck:  c.autoWay && !core.ProposalValidated(c.proposal, c.approval, r.verify),
		CoveredBy: r.native.rt.tr.T(message, covered), ApprovalID: approvalID, PreflightID: r.declared.ID,
		Now: nowISO(r.native), Location: r.native.rt.loc, Translator: r.native.rt.tr}
	if r.target.Proposal != nil {
		id := cmdMustInt(r.target.Proposal, "id")
		in.ProposalID = &id
	}
	return in
}

// A mail goes to the owner alone.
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
	r.keepMarkApproval(c)
	r.journal(d.kind+core.SendJournalUncertainSuffix, d.target, d.approval, c.markedText)
	if r.first != nil {
		return r.fail(core.UncertainFirstSendFailure(d.reserved.SendID, r.first.names, cause, r.native.rt.tr))
	}
	return r.fail(core.UncertainSendFailure(d.reserved.SendID, cause, r.native.rt.tr))
}

// A journal that cannot be written is a warning: the database records the send.
func (r *sendRun) journal(kind, target, approval, text string) string {
	path, warning := appendWriteJournal(r.native, nowISO(r.native), kind, target, approval, text)
	if warning != "" {
		r.warnings = append(r.warnings, warning)
	}
	return path
}

// The warning is "" when the line was written.
func appendWriteJournal(native nativeRead, at, kind, target, approval, text string) (string, string) {
	path := journalPathFor(native)
	line, err := core.SendJournalLine(at, kind, target, approval, text)
	if err == nil {
		err = appendJournalLine(path, line)
	}
	if err != nil {
		return path, native.rt.tr.T("msg.services_envoi.write_log_not_written", core.StringParam("erreur", err.Error()))
	}
	return path, ""
}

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

func (r *sendRun) channelName() string {
	if title := cmdRowString(r.target.Channel, "titre"); title != "" {
		return title
	}
	return cmdRowString(r.target.Channel, "ref_externe")
}

func (r *sendRun) connectorLabel() string {
	if label := r.connector.Capabilities().Label; label != "" {
		return label
	}
	return cmdRowString(r.target.Channel, "systeme")
}
