// The real write of a native `mail create`, `mail reply` or `mail forward`, once every guardrail let it through
// (ported from the second half of `cmd_mail` and from `_deposer_brouillon` in `assistant/services_mail.py`): the
// owner's approval recorded, the authorization of the pre-flight, then either a draft (pre-flight consumed, no send
// row) or a send: the reservation, the one external write, the release after a failure that proves nothing left or
// the uncertain journal line after any other, and the completion.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"cmp"
	"context"
	"slices"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// mailDelivery is what one write needs besides its summary.
type mailDelivery struct {
	conn       core.ConnectorRead
	plan       mailWritePlan
	summary    mailWriteSummary
	prop       *store.MailProposalRow
	text       string
	write      core.MailWrite
	auth       core.WriteAuthorization
	writer     core.ConnectorMailWrite
	approvalID *int64
	approval   string // `ref_parole`
}

func (d *mailDelivery) messageID() *int64 {
	if d.plan.msg == nil {
		return nil
	}
	return &d.plan.msg.ID
}

// deliver writes the mail: as a draft when asked for one, else as a reserved send.
func (r *mailWriteRun) deliver(ctx context.Context, d *mailDelivery) int {
	approval, outcome := r.recordApproval()
	if outcome != nil {
		return outcome.code
	}
	if err := r.traceApprovals(ctx, d, approval); err != nil {
		return r.fail(err)
	}
	var err error
	if d.auth, err = r.authorizeMail(d); err != nil {
		return r.fail(err)
	}
	if d.writer, err = r.mailWriter(d); err != nil {
		return r.fail(err)
	}
	if d.write, err = r.outgoingMail(d); err != nil {
		return r.fail(err)
	}
	if d.summary.draft {
		return r.deliverDraft(ctx, d)
	}
	return r.deliverSend(ctx, d)
}

// recordApproval records the `--approval` of the command (`exiger_ligne`), nil when none was given.
func (r *mailWriteRun) recordApproval() (*int64, *gateOutcome) {
	if !r.v.has("parole") {
		return nil, nil
	}
	approval, outcome := requireApproval(r.native, r.v, r.internal, textOptPtr(r.v, "parole"), r.wantJSON,
		r.stdout, r.stderr)
	if outcome != nil {
		return nil, outcome
	}
	return &approval.ID, nil
}

// traceApprovals names the approvals the mail rests on: the one of the answered proposal, then the given one.
func (r *mailWriteRun) traceApprovals(ctx context.Context, d *mailDelivery, given *int64) error {
	var rows []*core.ApprovalRow
	if d.prop != nil && d.prop.Approval != nil {
		row := d.prop.Approval.Row()
		rows = append(rows, &row)
		d.approvalID = &d.prop.Approval.ID
	}
	if given != nil {
		record, found, err := r.native.db.ApprovalByID(ctx, *given)
		if err != nil {
			return err
		}
		if found {
			row := record.Row()
			rows = append(rows, &row)
			d.approvalID = given
		}
	}
	d.approval = core.TraceApprovals(rows, r.native.rt.tr) + " ; " + core.PreflightReference(d.summary.pf.Sealed.ID)
	return nil
}

// authorizeMail issues the authorization of the one write from the confirmed pre-flight.
func (r *mailWriteRun) authorizeMail(d *mailDelivery) (core.WriteAuthorization, error) {
	write := core.AuthorizedWrite{Subject: d.plan.provider, Action: core.PreflightActionMail,
		TargetRef: core.WriteMailRef(r.operation)}
	if d.plan.accountCfg != nil && d.plan.accountCfg.Slug != "" {
		write.Subject = d.plan.accountCfg.Slug
	}
	sealed := d.summary.pf.Sealed
	return core.AuthorizeWrite(&sealed, write, nowISO(r.native), r.native.rt.tr)
}

// mailWriter is the write port of the connector. A trial database has none: nothing ever leaves it.
func (r *mailWriteRun) mailWriter(d *mailDelivery) (core.ConnectorMailWrite, error) {
	tr := r.native.rt.tr
	if d.plan.provider == demo.Name {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: tr.T("msg.demo.nothing_sent")}
	}
	return connectors.Ability[core.ConnectorMailWrite](d.conn, "repondre_mail", tr)
}

// outgoingMail is the mail as the connector receives it, its files read.
func (r *mailWriteRun) outgoingMail(d *mailDelivery) (core.MailWrite, error) {
	s := d.summary
	mail := core.MailWrite{Operation: r.operation, Recipients: s.recipients.MailRecipients, Subject: s.subject,
		HTMLBody: s.html, DraftOnly: s.draft}
	if d.plan.msg != nil {
		mail.OriginalRef = d.plan.msg.RefMessage
	}
	for _, item := range slices.Concat(s.attachments, s.inlineImages) {
		content, refusal := readBoundedFile(item.Path, r.native.rt.tr)
		if refusal == nil && core.SealBytes(content) != item.Seal {
			refusal = &core.Refusal{Code: core.CodeAttachmentForbidden, RuleFirst: true,
				Rule: r.native.rt.tr.T("msg.mail.rule_attachments"),
				Reason: r.native.rt.tr.T("msg.services_mail.attachment_unreadable",
					core.StringParam("chemin", item.Path), core.StringParam("erreur", "content changed"))}
		}
		if refusal != nil {
			return core.MailWrite{}, core.NewRefusals(*refusal)
		}
		mail.Files = append(mail.Files, core.OutgoingFile{Name: item.Name, Type: item.MIME, ContentID: item.ContentID,
			Content: content})
	}
	for _, f := range s.origAttachments {
		mail.OriginalFiles = append(mail.OriginalFiles, core.SourceFile{Name: f.Name, Size: f.Size})
	}
	return mail, nil
}

// deliverDraft leaves a checked draft and sends nothing: any failure confirms the pre-flight again.
func (r *mailWriteRun) deliverDraft(ctx context.Context, d *mailDelivery) int {
	preflightID := d.summary.pf.Sealed.ID
	if err := r.native.db.ConsumeDraftPreflight(ctx, preflightID, d.text, nowISO(r.native), r.native.rt.tr); err != nil {
		return r.fail(err)
	}
	receipt, err := d.writer.WriteMail(ctx, d.auth, d.write)
	if err != nil {
		if rerr := r.native.db.ReleaseDraftPreflight(ctx, preflightID); rerr != nil {
			return r.failUsage(rerr.Error())
		}
		return r.fail(err)
	}
	r.journalMail(d, core.MailJournalDraft)
	by := cmp.Or(r.v.globals.actor, "assistant")
	if err := r.native.db.NoteMailDraft(ctx, preflightID, receipt.DraftRef, by); err != nil {
		return r.failUsage(err.Error())
	}
	value := core.MailDraftValue(renderMailDryRun(r.native, d.summary), receipt.DraftRef, d.approval, receipt.Verified,
		r.native.rt.tr)
	return succeed(r.native, r.internal, value, r.warnings, r.wantJSON, r.stdout, r.stderr)
}

// deliverSend reserves the send, writes it once, and settles the reservation by the outcome of the write.
func (r *mailWriteRun) deliverSend(ctx context.Context, d *mailDelivery) int {
	sendID, err := r.native.db.ReserveMailSend(ctx, r.mailReservation(d))
	if err != nil {
		return r.fail(err)
	}
	receipt, err := d.writer.WriteMail(ctx, d.auth, d.write)
	if err == nil {
		label := cmp.Or(d.conn.Capabilities().Label, d.plan.provider)
		err = core.MailHTTPFailure(label, receipt.Status, r.native.rt.tr)
	}
	if err != nil {
		return r.mailWriteFailed(ctx, d, sendID, err)
	}
	return r.completeMail(ctx, d, sendID, receipt)
}

func (r *mailWriteRun) mailReservation(d *mailDelivery) store.MailSendReservation {
	channel := d.plan.channel
	return store.MailSendReservation{Operation: r.operation, ProposalID: proposalIDOf(d.prop),
		MessageID: d.messageID(), ChannelID: channel.ID, AccountID: channel.AccountID, SpaceID: channel.SpaceID,
		Mark: d.summary.mode.Mark, RuleID: d.summary.mode.RuleID, ApprovalID: d.approvalID, Text: d.text,
		Key: d.summary.reservationKey, PreflightID: d.summary.pf.Sealed.ID, Now: nowISO(r.native),
		Translator: r.native.rt.tr}
}

func proposalIDOf(prop *store.MailProposalRow) *int64 {
	if prop == nil {
		return nil
	}
	return &prop.ID
}

// mailWriteFailed settles a failed send: released when nothing left, kept with an uncertain journal line otherwise.
func (r *mailWriteRun) mailWriteFailed(ctx context.Context, d *mailDelivery, sendID int64, cause error) int {
	if !core.WriteMayHaveLeft(cause) {
		if err := r.native.db.ReleaseSend(ctx, sendID, nil); err != nil {
			return r.failUsage(err.Error())
		}
		return r.fail(cause)
	}
	r.journalMail(d, core.MailJournalKind(r.operation)+core.SendJournalUncertainSuffix)
	return r.fail(core.UncertainMailFailure(sendID, cause, r.native.rt.tr))
}

// journalMail appends one line to the write journal and answers its path. A journal that cannot be written is a
// warning: the database records the send.
func (r *mailWriteRun) journalMail(d *mailDelivery, kind string) string {
	path := writesLogPath()
	line, err := core.SendJournalLine(nowISO(r.native), kind, core.MailJournalTarget(d.messageID()), d.approval, d.text)
	if err == nil {
		err = appendJournalLine(path, line)
	}
	if err != nil {
		r.warnings = append(r.warnings, r.native.rt.tr.T("msg.services_envoi.write_log_not_written",
			core.StringParam("erreur", err.Error())))
	}
	return path
}

// completeMail records a mail that went out and answers it.
func (r *mailWriteRun) completeMail(ctx context.Context, d *mailDelivery, sendID int64,
	receipt core.MailReceipt) int {
	tr := r.native.rt.tr
	journal := r.journalMail(d, core.MailJournalKind(r.operation))
	done, err := r.native.db.CompleteMailSend(ctx, store.MailCompletion{SendID: sendID, Operation: r.operation,
		ProposalID: proposalIDOf(d.prop), MessageID: d.messageID(), ChannelID: d.plan.channel.ID,
		System: d.plan.channel.System, MessageRef: receipt.MessageRef, Status: receipt.Status,
		Refused: receipt.RefusedRecipients, PreflightID: d.summary.pf.Sealed.ID,
		By: cmp.Or(r.v.globals.actor, "assistant"), Now: nowISO(r.native), Translator: tr})
	if err != nil {
		return r.failUsage(err.Error())
	}
	if len(receipt.RefusedRecipients) > 0 {
		r.warnings = append(r.warnings, core.PartialRefusalWarning(sendID, receipt.RefusedRecipients, tr))
	}
	if done.Deferred != nil {
		r.warnings = append(r.warnings, done.Deferred.Reminder)
	}
	commitment, err := r.native.db.SendCommitment(ctx, sendID)
	if err != nil {
		return r.failUsage(err.Error())
	}
	answer := core.MailDone{SendID: sendID, Status: receipt.Status, Approval: d.approval, MessageID: d.messageID(),
		Journal: journal, Verified: receipt.Verified, Refused: receipt.RefusedRecipients, Commitment: commitment,
		ClosedIDs: done.ClosedIDs, Deferred: done.Deferred}
	if d.plan.msg != nil {
		answer.MessageStatus, _ = core.MailStatusAfterSend(sendID, r.operation, receipt.RefusedRecipients, tr)
	}
	answer.MemoryPrompts = r.mailMemoryPrompts(ctx, d, done.Deferred)
	value := core.MailSentValue(renderMailDryRun(r.native, d.summary), answer, tr)
	return succeed(r.native, r.internal, value, r.warnings, r.wantJSON, r.stdout, r.stderr)
}

// mailMemoryPrompts is the trailing block of the send, nil when nothing is prompted. A failure is a warning: it never
// fails a send that went out.
func (r *mailWriteRun) mailMemoryPrompts(ctx context.Context, d *mailDelivery,
	deferred *core.OwedQualifications) *core.OrderedObject {
	tr := r.native.rt.tr
	warn := func(err error) *core.OrderedObject {
		r.warnings = append(r.warnings, store.BriefPartMissingWarning(tr, "memory_prompts", err))
		return nil
	}
	recipients, err := r.native.db.NonOwnerPersons(ctx, d.summary.personIDs)
	if err != nil {
		return warn(err)
	}
	pf := d.summary.pf
	block, found, err := r.native.db.MemoryPromptsForSend(ctx, store.MemoryPromptsSend{
		ChannelType: d.plan.channel.Type, MessageID: d.messageID(), Preflight: true,
		PreflightCreatedAt: pf.CreatedAt, PreflightTopicID: pf.TopicID, RecipientIDs: recipients,
		RawRecipients:      d.summary.rawRecipients,
		ExcludeUnqualified: deferred != nil && len(deferred.Contacts) > 0, Now: nowISO(r.native)}, tr)
	if err != nil {
		return warn(err)
	}
	if !found {
		return nil
	}
	return &block
}
