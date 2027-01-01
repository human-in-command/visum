// `proposal decide` writes nothing until every check passes: the proposal is open and asked to the owner;
// their approval follows the question, comes from their thread and serves once.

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

var proposalAnswerValues = []string{core.AnswerValidatedAsIs, core.AnswerCorrected, core.AnswerRefused, core.AnswerNoFollowUp}

var proposalDropMessageValues = []string{core.MessageStatusClosed, core.MessageStatusToReply}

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

func proposalDropVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ids := core.DedupeProposalIDs(parseProposalIDs(v.positionals))
	status := core.ResolveDropMessageStatus(v.choice("messages"))
	items, err := native.db.DropProposals(context.Background(), store.ProposalDropInput{
		IDs:           ids,
		MessageStatus: status,
		Reason:        v.text("raison"),
		By:            v.globals.actor,
		Now:           nowISO(native),
		Translator:    native.rt.tr,
	})
	if err != nil {
		return proposalDropFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, proposalDropResultValue(items), nil, wantJSON, stdout, stderr)
}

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
			core.ProposalNotDroppable(conflict.ID, conflict.State, conflict.Action, native.rt.tr),
			wantJSON, stdout, stderr)
	}
	return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
}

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

func proposalDecideVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	id := v.posInt(0)
	facts, err := native.db.ProposalDecisionFactsOf(ctx, id)
	if err != nil {
		return proposalDecideFailure(native, internal, id, err, wantJSON, stdout, stderr)
	}
	tr := native.rt.tr
	if !core.ProposalDecidable(facts.State, facts.Action) {
		return refuseNotDecidable(native, internal, facts, wantJSON, stdout, stderr)
	}
	answer := v.choice("reponse")
	finalText, err := core.DecisionText(answer, facts.Text, v.text("texte_final"), tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr)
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

func textValueOf(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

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
		return refuseNotDecidable(native, internal, facts, wantJSON, stdout, stderr)
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}

func refuseNotDecidable(native nativeRead, internal string, facts store.ProposalDecisionFacts, wantJSON bool,
	stdout, stderr io.Writer) int {
	refusal := core.ProposalNotDecidable(facts.ID, facts.State, facts.Action, native.rt.tr)
	if core.DecidedYes(facts.State, facts.Action, facts.Answer) {
		refusal = core.ProposalAlreadyDecided(facts.ID, facts.State, facts.Action, facts.KeyMayDrop, native.rt.tr)
	}
	return writeAppFailure(native, internal, refusal, wantJSON, stdout, stderr)
}

// false: the approval is refused and the exit code is already written.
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

func scopedStep(row core.ApprovalRow) core.ApprovalStep {
	if row.IsNotes() {
		return core.ApprovalCheckNotes
	}
	return core.ApprovalAskBridge
}

// As Python spells it: "None" outside bridge mode; in bridge mode an absent channel is a
// configuration error.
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

func verdictOf(card store.ProposalShowResult, answerID int64) string {
	for _, a := range card.Answers {
		if a.ID == answerID {
			return a.Verdict
		}
	}
	return ""
}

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
	return []core.Field{fld("regles_montrees", core.ListValue(items)), fld("question", core.StringValue(native.rt.tr.Advice(key)))}
}
