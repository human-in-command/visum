// The completion of a native `send` whose write went out (ported from the end of `cmd_envoyer` in
// `assistant/services_envoi.py`): the line of the write journal, then one transaction that records the send, then the
// answer: the report owed to the owner, the follow-up a commitment asks, the reminder of the qualifications still owed
// and the memory prompts, which never fail the send. The report of an automatic send is planned before the
// reservation, since a report that goes over the bridge makes the whole send Python's.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"cmp"
	"context"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// planReport is the report owed after the send (`compte_rendu`), nil for a send the owner validated, and whether the
// bridge would send it right after the send, which only Python does.
func (r *sendRun) planReport(ctx context.Context, c *sendCheck) (*core.SendReport, bool, error) {
	if !c.autoWay {
		return nil, false, nil
	}
	phase, found, err := r.native.db.Setting(ctx, "phase")
	if err != nil {
		return nil, false, err
	}
	if !found {
		phase = core.PhaseAdoption
	}
	report, handOver := core.PlanSendReport(true, phase, c.facts.MandateSupervision,
		cmdRowString(r.target.Channel, "type"), r.v.flag("sans_pont"), r.native.rt.tr)
	return report, handOver, nil
}

// complete records a send that went out and answers it. The journal line comes first: a journal that cannot be
// written is a warning, the database records the send.
func (r *sendRun) complete(ctx context.Context, c *sendCheck, d *sendDelivery, receipt core.WriteReceipt,
	report *core.SendReport) int {
	tr := r.native.rt.tr
	journal := r.journal(d.kind, d.target, d.approval, c.markedText)
	hot := core.HotChatMinutes
	if minutes, ok := r.native.conf.Int("collecte", "conversation_minutes"); ok {
		hot = minutes
	}
	messageID := cmdMustInt(r.target.Message, "id")
	done, err := r.native.db.CompleteSend(ctx, store.SendCompletion{SendID: d.reserved.SendID,
		ProposalID: d.reserved.ProposalID, MessageID: messageID, ChannelID: cmdMustInt(r.target.Channel, "id"),
		System: cmdRowString(r.target.Channel, "systeme"), MessageRef: receipt.MessageRef, Status: receipt.Status,
		Mark: c.mode.Mark, DefaultMark: c.defaultMark, MarkApprovalID: c.markApproval, HotMinutes: hot, PreflightID: r.declared.ID,
		By: cmp.Or(r.v.globals.actor, "assistant"), Now: nowISO(r.native), Translator: tr})
	if err != nil {
		return r.failUsage(err.Error())
	}
	if done.Deferred != nil {
		r.warnings = append(r.warnings, done.Deferred.Reminder)
	}
	commitment, err := r.native.db.SendCommitment(ctx, d.reserved.SendID)
	if err != nil {
		return r.failUsage(err.Error())
	}
	answer := core.SendDone{SendID: d.reserved.SendID, ProposalID: d.reserved.ProposalID, MessageID: messageID,
		MessageRef: receipt.MessageRef, Status: receipt.Status, Approval: d.approval, Journal: journal, Report: report,
		HTML: c.html, Commitment: commitment, ClosedIDs: done.ClosedIDs, Deferred: done.Deferred}
	answer.ImagesCheck = r.imagesCheck(c, receipt)
	answer.MemoryPrompts = r.memoryPrompts(ctx, c, messageID, done.Deferred)
	return succeed(r.native, r.internal, core.SendDoneValue(r.summaryOf(c), answer, tr), r.warnings, r.wantJSON,
		r.stdout, r.stderr)
}

// memoryPrompts is the trailing block of the send (`pour_envoi`), nil when nothing is prompted. A failure is a
// warning: it never fails a send that went out (`_essayer`).
func (r *sendRun) memoryPrompts(ctx context.Context, c *sendCheck, messageID int64,
	deferred *core.OwedQualifications) *core.OrderedObject {
	tr := r.native.rt.tr
	in := store.MemoryPromptsSend{ChannelType: cmdRowString(r.target.Channel, "type"), MessageID: &messageID,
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
