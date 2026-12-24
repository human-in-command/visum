// The native `proposal decide` (ported from `cmd_proposition_decider` of `assistant/services_envoi.py`): the owner's
// answer to a proposal, backed by their approval. The proposal must still be open and asked to them; the approval must
// follow the question, come from the owner's thread and serve once. The checks run in the order of the reference and
// nothing is written before they pass. With `[approval] verify = bridge` the gate hands the whole command line to Python.

//nolint:misspell // the internal command and dest names of the registry are French, byte for byte
package main

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// proposalAnswerValues are the stored answers of the owner to a proposal.
var proposalAnswerValues = []string{core.AnswerValidatedAsIs, core.AnswerCorrected, core.AnswerRefused, core.AnswerNoFollowUp}

// proposalDropMessageValues are the stored target message statuses for `proposal drop --messages`.
var proposalDropMessageValues = []string{core.MessageStatusClosed, core.MessageStatusToReply}

// proposalDropDecl is the native `proposal drop ID [ID ...] [--messages {closed,to_reply}] [--reason ...]`.
func proposalDropDecl() verbDecl {
	return verbDecl{
		internal: "proposition abandonner",
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true, variadic: true, help: "arg.proposal drop.id"}},
			options: []optDecl{
				{flag: "--messages", dest: "messages", kind: optChoice, choices: proposalDropMessageValues, help: "arg.proposition abandonner.messages"},
				{flag: "--reason", dest: "raison", kind: optText, help: "arg.proposition abandonner.raison"},
			},
		},
		native: proposalDropVerb,
	}
}

// proposalDropVerb answers `proposal drop`.
func proposalDropVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ids := core.DedupeProposalIDs(parseProposalIDs(v.positionals))
	status := core.ResolveDropMessageStatus(v.choice("messages"))
	items, err := native.db.DropProposals(context.Background(), store.ProposalDropInput{
		IDs:           ids,
		MessageStatus: status,
		Reason:        v.text("raison"),
		By:            v.globals.actor,
		Now:           nowISO(native),
	})
	if err != nil {
		return proposalDropFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, proposalDropResultValue(items), nil, wantJSON, stdout, stderr)
}

// parseProposalIDs converts validated integer positional tokens into int64 proposal IDs.
func parseProposalIDs(raws []string) []int64 {
	ids := make([]int64, 0, len(raws))
	for _, raw := range raws {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// proposalDropFailure maps a storage failure of `proposal drop` to its catalogue refusal.
func proposalDropFailure(native nativeRead, internal string, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	var notFound *store.ProposalNotFoundError
	if errors.As(err, &notFound) {
		reason := native.rt.tr.T("msg.services_envoi.proposal_not_found", core.IntParam("id", notFound.ID))
		return failCode(native, internal, "proposition_introuvable", reason, wantJSON, stdout, stderr)
	}
	var conflict *store.ProposalDropConflictError
	if errors.As(err, &conflict) {
		return writeAppFailure(native, internal,
			core.ProposalNotDecidable(conflict.ID, conflict.State, conflict.Action, native.rt.tr),
			wantJSON, stdout, stderr)
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}

// proposalDropResultValue formats a single dropped proposal directly, or wraps multiple under `propositions`.
func proposalDropResultValue(items []store.ProposalDropItem) core.Value {
	if len(items) == 1 {
		return proposalDropItemValue(items[0])
	}
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = proposalDropItemValue(item)
	}
	return objectOf(fld("propositions", core.ListValue(values)))
}

// proposalDropItemValue renders one dropped proposal with optional settled message status and IDs.
func proposalDropItemValue(item store.ProposalDropItem) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(item.ID)),
		fld("etat", core.StringValue(item.State)),
	)
	if len(item.SettledIDs) > 0 {
		obj.Set("message_statut", core.StringValue(item.MessageStatus))
		obj.Set("ids", int64ListValue(item.SettledIDs))
	}
	return core.ObjectValue(obj)
}

// proposalDecideDecl is the native `proposal decide ID --answer ... --approval ... [--final-text ...] [--remark ...]`.
func proposalDecideDecl() verbDecl {
	return verbDecl{
		internal: "proposition decider",
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.proposal decide.id"}},
			options: []optDecl{
				{flag: "--answer", dest: "reponse", kind: optChoice, choices: proposalAnswerValues, required: true, help: "arg.proposal decide.answer"},
				approvalOptionAs(true, "arg.proposition decider.parole"),
				{flag: "--final-text", dest: "texte_final", kind: optText, help: "arg.proposal decide.final-text"},
				{flag: "--remark", dest: "remarque", kind: optText, help: "arg.proposal decide.remark"},
			},
		},
		native: proposalDecideVerb,
	}
}

// proposalDecideVerb answers `proposal decide`.
func proposalDecideVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	id := v.posInt(0)
	facts, err := native.db.ProposalDecisionFactsOf(ctx, id)
	if err != nil {
		return proposalDecideFailure(native, internal, id, err, wantJSON, stdout, stderr)
	}
	tr := native.rt.tr
	if !core.ProposalDecidable(facts.State, facts.Action) {
		return writeAppFailure(native, internal, core.ProposalNotDecidable(id, facts.State, facts.Action, tr),
			wantJSON, stdout, stderr)
	}
	answer := v.choice("reponse")
	finalText, err := core.DecisionText(answer, facts.Text, v.text("texte_final"), tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	approval, outcome := requireLinkedApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr)
	if outcome != nil {
		return outcome.code
	}
	if code, ok := refuseDecisionApproval(native, internal, approval.ID, facts, wantJSON, stdout, stderr); !ok {
		return code
	}
	done, err := native.db.DecideProposal(ctx, store.ProposalDecisionInput{ProposalID: id, Answer: answer,
		FinalText: finalText, Remark: textOptPtr(v, "remarque"), Verdict: core.RegisterVerdict(textValueOf(facts.Judgment), answer),
		ApprovalID: approval.ID, By: v.globals.actor, Now: nowISO(native)})
	if err != nil {
		return proposalDecideFailure(native, internal, id, err, wantJSON, stdout, stderr)
	}
	return answerDecision(native, internal, id, answer, done, wantJSON, stdout, stderr)
}

// textValueOf is the text of an optional value, empty when absent.
func textValueOf(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// proposalDecideFailure maps a storage failure of the decision to its catalogue refusal.
func proposalDecideFailure(native nativeRead, internal string, id int64, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	switch {
	case errors.Is(err, store.ErrProposalNotFound):
		reason := native.rt.tr.T("msg.services_envoi.proposal_not_found", core.IntParam("id", id))
		return failCode(native, internal, "proposition_introuvable", reason, wantJSON, stdout, stderr)
	case errors.Is(err, store.ErrProposalNotDecidable):
		facts, ferr := native.db.ProposalDecisionFactsOf(context.Background(), id)
		if ferr != nil {
			return failUsage(native, internal, ferr.Error(), wantJSON, stdout, stderr)
		}
		return writeAppFailure(native, internal, core.ProposalNotDecidable(id, facts.State, facts.Action, native.rt.tr),
			wantJSON, stdout, stderr)
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}

// refuseDecisionApproval checks the approval against the question (`refus_liaison_decision`): it answers false with
// the exit code already written when the approval is refused.
func refuseDecisionApproval(native nativeRead, internal string, approvalID int64, facts store.ProposalDecisionFacts,
	wantJSON bool, stdout, stderr io.Writer) (int, bool) {
	ctx := context.Background()
	record, found, err := native.db.ApprovalByID(ctx, approvalID)
	if err != nil || !found {
		return failUsage(native, internal, "the approval of the decision is not stored", wantJSON, stdout, stderr), false
	}
	used, err := native.db.ApprovalUsed(ctx, approvalID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	thread, err := ownerThreadText(native)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr), false
	}
	refusals := core.ApprovalDecisionRefusals(record.Row(), thread, used, facts.QuestionAt, native.rt.tr)
	// a key with a reach learns nothing of a verified approval it cites
	if len(refusals) > 0 && native.db.Reach() != nil && !record.Row().IsDeclared() {
		return writeAppFailure(native, internal, core.ScopedApprovalRefusal(scopedStep(record.Row()), native.rt.tr), wantJSON, stdout, stderr), false
	}
	if len(refusals) > 0 {
		return writeAppFailure(native, internal, core.NewRefusals(refusals...), wantJSON, stdout, stderr), false
	}
	return 0, true
}

// scopedStep is the check a verified approval went through: the notes chat, or the control bridge.
func scopedStep(row core.ApprovalRow) core.ApprovalStep {
	if row.IsNotes() {
		return core.ApprovalCheckNotes
	}
	return core.ApprovalAskBridge
}

// ownerThreadText is the owner's control thread as Python spells it: the configured channel in bridge mode (a configuration error when it is
// absent), "None" otherwise (`str(notification.fil_titulaire(conf))`).
func ownerThreadText(native nativeRead) (string, error) {
	mode, err := core.ConfiguredNotificationMode(native.conf, native.rt.tr)
	if err != nil {
		return "", err
	}
	if mode != "bridge" {
		return "None", nil
	}
	return bridgeSetting(native, "owner_channel")
}

// answerDecision writes the answer of a decided proposal: the answer row, the proposal, the verdict, and what the
// decision settled or asks next.
func answerDecision(native nativeRead, internal string, id int64, answer string, done store.ProposalDecisionResult,
	wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	card, err := native.db.ProposalShow(ctx, id)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	var stored core.Value
	for _, a := range card.Answers {
		if a.ID == done.AnswerID {
			stored = ownerAnswerValue(a)
		}
	}
	fields := []core.Field{
		fld("reponse_titulaire", stored),
		fld("proposition", proposalProfileValue(card.Proposal)),
		fld("verdict", core.StringValue(verdictOf(card, done.AnswerID))),
	}
	if core.DecisionTeachesRules(answer) {
		shown, err := native.db.RulesShownFor(ctx, id, nowISO(native))
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		fields = append(fields, shownRulesFields(native, shown)...)
	}
	warnings := []string{}
	if len(done.SettledIDs) > 0 {
		ids := make([]core.Value, len(done.SettledIDs))
		for i, settled := range done.SettledIDs {
			ids[i] = core.IntValue(settled)
		}
		fields = append(fields, fld("message_statut", core.StringValue(done.Status)), fld("ids", core.ListValue(ids)))
		warnings = append(warnings, native.rt.tr.T("msg.services_envoi.decision_settled_"+answer,
			core.StringParam("ids", settledIDsText(done.SettledIDs))))
	}
	return succeed(native, internal, objectOf(fields...), warnings, wantJSON, stdout, stderr)
}

// verdictOf is the verdict stored with an answer.
func verdictOf(card store.ProposalShowResult, answerID int64) string {
	for _, a := range card.Answers {
		if a.ID == answerID {
			return a.Verdict
		}
	}
	return ""
}

// settledIDsText is "#3, #5": the settled messages in a sentence.
func settledIDsText(ids []int64) string {
	text := ""
	for i, id := range ids {
		if i > 0 {
			text += ", "
		}
		text += "#" + strconv.FormatInt(id, 10)
	}
	return text
}

// shownRulesFields are the rules shown for the proposal and the question that follows a correction or a refusal.
func shownRulesFields(native nativeRead, shown []store.ShownRule) []core.Field {
	items := make([]core.Value, len(shown))
	for i, rule := range shown {
		fields := []core.Field{fld("id", core.IntValue(rule.ID)), fld("texte", core.StringValue(rule.Text))}
		if rule.ToSort {
			fields = append(fields, fld("a_trier", core.BoolValue(true)))
		}
		if rule.EndsAt != nil && *rule.EndsAt != "" {
			fields = append(fields, fld("fin_le", core.StringValue(localInstant(*rule.EndsAt, native))))
		}
		items[i] = objectOf(fields...)
	}
	key := "msg.services_brief.missing_rule"
	if len(shown) > 0 {
		key = "msg.services_brief.which_rule"
	}
	return []core.Field{fld("regles_montrees", core.ListValue(items)), fld("question", core.StringValue(native.rt.tr.M(key)))}
}
