//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"cmp"
	"context"
	"errors"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// nil report for a send the owner validated
type sendReportPlan struct {
	report *core.SendReport
	post   bool
}

// planned, and `[notification] mode` validated, before the reservation
func (r *sendRun) planReport(ctx context.Context, c *sendCheck) (sendReportPlan, error) {
	if !c.autoWay {
		return sendReportPlan{}, nil
	}
	phase, found, err := r.native.db.Setting(ctx, "phase")
	if err != nil {
		return sendReportPlan{}, err
	}
	if !found {
		phase = core.PhaseAdoption
	}
	channelType := cmdRowString(r.target.Channel, "type")
	if r.first != nil {
		channelType = "" // `envoyer` reports a first message whatever its conversation
	}
	report, post := core.PlanSendReport(true, phase, c.facts.MandateSupervision, channelType, r.v.flag("sans_pont"),
		r.native.rt.tr)
	if err := core.RequireSendReport(report, r.v.flag("sans_pont"), r.native.rt.tr); err != nil {
		return sendReportPlan{}, err
	}
	plan := sendReportPlan{report: report, post: post}
	if !post {
		return plan, nil
	}
	if _, err := core.ConfiguredNotificationMode(r.native.conf, r.native.rt.tr); err != nil {
		return plan, err
	}
	return plan, nil
}

// the journal line comes first; a journal that cannot be written is a warning, the database records the send
func (r *sendRun) journalAccepted(c *sendCheck, d *sendDelivery) {
	r.keepMarkApproval(c)
	d.journal = r.journal(d.kind, d.target, d.approval, c.markedText)
}

func (r *sendRun) complete(ctx context.Context, c *sendCheck, d *sendDelivery, receipt core.WriteReceipt,
	plan sendReportPlan) int {
	tr := r.native.rt.tr
	hot := core.HotChatMinutes
	if minutes, ok := r.native.conf.Int(core.CollectSection, "conversation_minutes"); ok {
		hot = minutes
	}
	messageID := intField(r.target.Message, "id")
	channelID := cmdMustInt(r.target.Channel, "id")
	moved := d.channelID != 0 && d.channelID != channelID
	if d.channelID != 0 {
		channelID = d.channelID
	}
	done, err := r.native.db.CompleteSend(ctx, store.SendCompletion{SendID: d.reserved.SendID,
		ProposalID: d.reserved.ProposalID, MessageID: messageID, ChannelID: channelID, Moved: moved,
		System: cmdRowString(r.target.Channel, "systeme"), MessageRef: receipt.MessageRef, Status: receipt.Status,
		Mark: c.mode.Mark, DefaultMark: c.defaultMark, MarkApprovalID: c.markApproval, HotMinutes: hot, PreflightID: r.declared.ID,
		By: cmp.Or(r.v.globals.actor, "assistant"), Now: nowISO(r.native), Translator: tr})
	if err != nil {
		return r.fail(core.DeliveredNotRecorded(d.reserved.SendID, err, tr))
	}
	if done.Deferred != nil {
		r.warnings = append(r.warnings, done.Deferred.Reminder)
	}
	if plan.post {
		if err := r.postReport(ctx, c, d.reserved.SendID, plan.report); err != nil {
			var failure core.Failure
			if errors.As(err, &failure) {
				return r.fail(err)
			}
			r.warnings = append(r.warnings, tr.T("msg.services_envoi.report_not_recorded",
				core.IntParam("id", d.reserved.SendID), core.StringParam("erreur", err.Error())))
		}
	}
	commitment := sendCommitment(ctx, r.native, d.reserved.SendID, &r.warnings)
	if r.first != nil {
		first := core.FirstSendDone{SendID: d.reserved.SendID, ProposalID: d.reserved.ProposalID,
			ChannelID: channelID, ChatRef: d.chatRef, MessageRef: receipt.MessageRef, Status: receipt.Status,
			Approval: d.shown, Journal: d.journal, Report: plan.report, HTML: c.html, Commitment: commitment,
			ImagesCheck: r.imagesCheck(c, receipt), Deferred: done.Deferred,
			MemoryPrompts: r.memoryPrompts(ctx, c, nil, done.Deferred)}
		return succeed(r.native, r.internal, demoSimulatedAnswer(r.source.Provider,
			core.FirstSendDoneValue(r.firstSummaryOf(c), first, tr)), r.warnings, r.wantJSON, r.stdout, r.stderr)
	}
	answer := core.SendDone{SendID: d.reserved.SendID, ProposalID: d.reserved.ProposalID, MessageID: *messageID,
		MessageRef: receipt.MessageRef, Status: receipt.Status, Approval: d.shown, Journal: d.journal, Report: plan.report,
		HTML: c.html, Commitment: commitment, ClosedIDs: done.ClosedIDs, Deferred: done.Deferred}
	answer.ImagesCheck = r.imagesCheck(c, receipt)
	answer.MemoryPrompts = r.memoryPrompts(ctx, c, messageID, done.Deferred)
	return succeed(r.native, r.internal, demoSimulatedAnswer(r.source.Provider,
		core.SendDoneValue(r.summaryOf(c), answer, tr)), r.warnings, r.wantJSON, r.stdout, r.stderr)
}

func sendCommitment(ctx context.Context, native nativeRead, sendID int64, warnings *[]string) bool {
	commitment, err := native.db.SendCommitment(ctx, sendID)
	if err != nil {
		*warnings = append(*warnings, store.BriefPartMissingWarning(native.rt.tr, "commitment", err))
	}
	return commitment
}

// nil when nothing is prompted; a failure is a warning, it never fails a send that went out
func (r *sendRun) memoryPrompts(ctx context.Context, c *sendCheck, messageID *int64,
	deferred *core.OwedQualifications) *core.OrderedObject {
	if r.seal != core.SealNone { // nothing is asked to be remembered about a sealed person
		return nil
	}
	tr := r.native.rt.tr
	in := store.MemoryPromptsSend{ChannelType: cmdRowString(r.target.Channel, "type"), MessageID: messageID,
		Preflight: true, PreflightCreatedAt: r.declared.CreatedAt, PreflightTopicID: r.declared.TopicID,
		RecipientIDs: interlocutorIDs(c), ExcludeUnqualified: deferred != nil && len(deferred.Contacts) > 0,
		Now: nowISO(r.native)}
	block, found, err := r.native.db.MemoryPromptsForSend(ctx, in, tr)
	if err != nil {
		r.warnings = append(r.warnings, store.BriefPartMissingWarning(tr, "memory_prompts", err))
		return nil
	}
	if !found {
		return nil
	}
	return &block
}
