// The native `message qualify` command (ported from `message_qualifier` in `assistant/services_etat.py`):
// sets the status, topic, case and retry date of one message, or closes it with "no answer needed", and
// declares a follow-up. The refusals come in the order of the reference (unknown message, nothing to
// qualify, `--no-reply` with another status, an incoherent follow-up, an unknown topic or case, an
// unreadable date, then the optional approval); nothing is written on a refusal.
package main

import (
	"context"
	"io"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// messageQualifyDecl is the native `message qualify`.
func messageQualifyDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "id", required: true, help: "arg.message qualify.id"}},
		options: []optDecl{
			{flag: "--status", dest: "statut", kind: optChoice, choices: core.AllMessageStatuses, help: "arg.statut"}, //nolint:misspell // internal dest name
			{flag: "--topic", dest: "sujet", kind: optText, help: "arg.message qualifier.sujet"},                      //nolint:misspell // internal dest name
			{flag: "--no-reply", dest: "sans_reponse", kind: optFlag, help: "arg.message qualifier.sans-reponse"},     //nolint:misspell // internal dest name
			{flag: "--case", dest: "dossier", kind: optText, help: "arg.message qualifier.dossier"},                   //nolint:misspell // internal dest name
			{flag: "--retry", dest: "relance", kind: optText, help: "arg.message qualifier.relance"},                  //nolint:misspell // internal dest name
			{flag: "--todo", dest: "a_faire", kind: optText, help: "arg.message qualifier.a-faire"},                   //nolint:misspell // internal dest name
			{flag: "--ticket", dest: "ticket", kind: optText, help: "arg.message qualifier.ticket"},
			{flag: "--reason", dest: "raison", kind: optText, help: "arg.raison"},                               //nolint:misspell // internal dest name
			{flag: "--approval", dest: "parole", kind: optText, help: "arg.message qualifier.parole"},           //nolint:misspell // internal dest name
			{flag: "--full-rules", dest: "full_rules", kind: optFlag, help: "arg.message qualifier.full-rules"}, //nolint:misspell // internal dest name
		},
	}
}

// isClearWord reports whether a value is the word that clears a field, `none` or its stored form.
func isClearWord(value, stored string) bool { return value == "none" || value == stored }

// messageQualifyVerb answers `message qualify` natively.
func messageQualifyVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	raw := v.pos(0)
	id, err := parseStrictInt(strings.TrimSpace(raw))
	if err != nil {
		reason := numericIDReason(native, native.rt.tr.T("label.table.message"), raw) //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	row, err := native.db.QualifyRead(ctx, id)
	if err != nil {
		return messageFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if hidden, err := native.db.ReachHidesMessage(ctx, id); err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	} else if hidden {
		return writeAppFailure(native, internal, core.WriteTargetFound(native.db.Reach(), false), wantJSON, stdout, stderr)
	}
	in, chosen, code, ok := qualifyInput(native, v, internal, row, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	result, err := native.db.MessageQualify(ctx, in)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	blocks := native.db.QualifyBlocks(ctx, store.QualifyBlocksInput{Message: result.After, TopicGiven: v.has("sujet"), //nolint:misspell // internal dest name
		Status: in.Status, Compact: !v.flag("full_rules"), Now: in.Now, Location: native.rt.loc, Tr: native.rt.tr}) //nolint:misspell // internal dest name
	data, err := qualifyOutput(ctx, native, in, chosen, result, blocks)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, data, blocks.Warnings, wantJSON, stdout, stderr)
}

// qualifyInput runs the refusals of the reference in their order and resolves the gesture; the second result is
// the retry day Visum chose when none was named ("" otherwise).
func qualifyInput(native nativeRead, v *leafValues, internal string, row store.QualifyMessage, wantJSON bool,
	stdout, stderr io.Writer) (store.MessageQualifyInput, string, int, bool) {
	in := store.MessageQualifyInput{ID: row.ID, Status: v.choice("statut"), NoReply: v.flag("sans_reponse"), //nolint:misspell // internal dest names
		Reason: textOptPtr(v, "raison"), By: v.globals.actor, Now: nowISO(native)} //nolint:misspell // internal dest name
	refuse := func(reason string) (store.MessageQualifyInput, string, int, bool) {
		return in, "", failUsage(native, internal, reason, wantJSON, stdout, stderr), false
	}
	tr := native.rt.tr
	if !core.QualifyHasContent(in.NoReply, v.has("statut"), v.has("sujet"), v.has("dossier"), v.has("relance"), //nolint:misspell // internal dest names
		v.has("a_faire"), v.has("ticket")) {
		return refuse(tr.T("msg.services_etat.nothing_to_qualify")) //nolint:misspell // internal message key
	}
	if in.NoReply && in.Status != "" && in.Status != "clos" { //nolint:misspell // stored status value, shared with Python
		return refuse(tr.T("msg.services_etat.no_reply_closes")) //nolint:misspell // internal message key
	}
	in.Todo, in.Ticket = core.QualifyTrim(textOptPtr(v, "a_faire")), core.QualifyTrim(textOptPtr(v, "ticket")) //nolint:misspell // internal dest name
	retry := textOptPtr(v, "relance")                                                                          //nolint:misspell // internal dest name
	if retry != nil && *retry == "none" {
		cleared := core.QualifyClearedRetry
		retry = &cleared
	}
	chosen := ""
	dated := row.FollowUp && row.RetryAt != nil && *row.RetryAt != ""
	if core.DefaultRetryApplies(in.Todo, retry, dated) {
		table, err := core.ReadScheduleTable(native.conf)
		if err != nil {
			return in, "", writeFailure(internal, &core.AppError{Code: "config_invalide", Reason: err.Error()}, //nolint:misspell // catalogue internal code
				native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr), false
		}
		chosen = core.DefaultRetryDate(table, native.now, native.rt.loc)
		retry = &chosen
	}
	status := in.Status
	if in.NoReply {
		status = "clos" //nolint:misspell // stored status value, shared with Python
	} else if status == "" {
		status = row.Status
	}
	if key := core.CheckFollowUp(status, retry, in.Todo, row.FollowUp); key != "" {
		return refuse(tr.T(key))
	}
	code, ok := qualifyReferences(native, v, internal, &in, retry, wantJSON, stdout, stderr)
	return in, chosen, code, ok
}

// qualifyReferences resolves the topic, the case and the retry date, then the optional approval, in that order.
func qualifyReferences(native nativeRead, v *leafValues, internal string, in *store.MessageQualifyInput, retry *string,
	wantJSON bool, stdout, stderr io.Writer) (int, bool) {
	if ref := textOptPtr(v, "sujet"); ref != nil { //nolint:misspell // internal dest name
		in.SetTopic = true
		if !isClearWord(*ref, "aucun") { //nolint:misspell // internal word
			id, code, ok := topicIDOfRef(native, *ref, internal, wantJSON, stdout, stderr)
			if !ok {
				return code, false
			}
			in.TopicID = id
		}
	}
	if ref := textOptPtr(v, "dossier"); ref != nil { //nolint:misspell // internal dest name
		in.SetCase = true
		if !isClearWord(*ref, "aucun") { //nolint:misspell // internal word
			id, code, ok := caseIDOfRef(native, *ref, internal, wantJSON, stdout, stderr)
			if !ok {
				return code, false
			}
			in.CaseID = id
		}
	}
	if retry != nil {
		in.SetRetry = true
		if *retry == core.QualifyClearedRetry {
			in.RetryClosed = true
		} else {
			at, err := core.DeadlineInstant(*retry, native.rt.loc)
			if err != nil {
				reason := native.rt.tr.T("msg.services_memoire.bad_date", core.StringParam("texte", *retry)) //nolint:misspell // internal message key
				return failUsage(native, internal, reason, wantJSON, stdout, stderr), false
			}
			in.RetryAt = at
		}
	}
	paroleID, code, ok := memoryApproval(native, v, internal, false, wantJSON, stdout, stderr)
	in.ParoleID = paroleID
	return code, ok
}

// qualifyOutput is the answer: what changed, the message as it stands, the follow-up and the trailing
// `required_actions` of the message.
func qualifyOutput(ctx context.Context, native nativeRead, in store.MessageQualifyInput, chosen string,
	result store.MessageQualifyResult, blocks store.QualifyBlocks) (core.Value, error) {
	after := result.After
	fields := []core.Field{
		fld("id", core.IntValue(in.ID)),
		fld("modifies", englishFieldNames(native.rt.tr, result.Modified)),  //nolint:misspell // internal key, translated at the boundary
		fld("statut", core.StringValue(after.Status)),                      //nolint:misspell // internal key, translated at the boundary
		fld("sujet_id", int64PtrValue(after.TopicID)),                      //nolint:misspell // internal key, translated at the boundary
		fld("dossier_id", int64PtrValue(after.CaseID)),                     //nolint:misspell // internal key, translated at the boundary
		fld("relance_paris", localTextValue(after.RetryAt, native.rt.loc)), //nolint:misspell // internal key, translated at the boundary
	}
	if in.Todo != "" {
		fields = append(fields, fld("a_faire", core.StringValue(in.Todo))) //nolint:misspell // internal key, translated at the boundary
	}
	if chosen != "" {
		note := native.rt.tr.M("msg.services_suite.date_chosen", core.StringParam("le", chosen), core.IntParam("id", in.ID)) //nolint:misspell // internal param name
		fields = append(fields, fld("a_noter", core.StringValue(note)))                                                      //nolint:misspell // internal key, translated at the boundary
	}
	if in.Ticket != "" {
		fields = append(fields, fld("ticket", core.StringValue(in.Ticket)))
	}
	fields = append(fields, qualifyBlockFields(native, blocks)...)
	groups, err := native.db.GroupLinesFor(ctx, []int64{after.ChannelID}, native.rt.tr)
	if err != nil {
		return core.Value{}, err
	}
	block, found, err := native.db.RequiredActions(ctx, []store.RequiredMessage{after.Required()}, groups, native.rt.tr)
	if err != nil {
		return core.Value{}, err
	}
	if found {
		fields = append(fields, fld("required_actions", core.ObjectValue(block)))
	}
	return objectOf(fields...), nil
}

// qualifyBlockFields are the briefing blocks in the order of the reference: the rules of the topic, the agent
// of its project, the closing rules (joined to the first list when it stands), the line of the general rules,
// and what is left to do.
func qualifyBlockFields(native nativeRead, blocks store.QualifyBlocks) []core.Field {
	fields := []core.Field{}
	rules := blocks.TopicRules
	if len(rules) > 0 {
		fields = append(fields, fld("regles", briefRulesValue(rules))) //nolint:misspell // internal key, translated at the boundary
	}
	if blocks.Agent != nil {
		agent := routingAgentValue(*blocks.Agent).Object
		if len(blocks.OtherAgents) > 0 {
			others := make([]core.Value, len(blocks.OtherAgents))
			for i, other := range blocks.OtherAgents {
				others[i] = routingAgentValue(other)
			}
			agent.Set("autres", core.ListValue(others)) //nolint:misspell // internal key, translated at the boundary
		}
		fields = append(fields, fld("agent_projet", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("depot", core.StringValue(blocks.AgentRepo)), //nolint:misspell // internal key, translated at the boundary
			fld("agent", core.ObjectValue(agent)))))
	}
	if len(blocks.ClosingRules) > 0 {
		if len(rules) > 0 {
			fields[0] = fld("regles", briefRulesValue(append(slices.Clone(rules), blocks.ClosingRules...))) //nolint:misspell // internal key, translated at the boundary
		} else {
			fields = append(fields, fld("regles", briefRulesValue(blocks.ClosingRules))) //nolint:misspell // internal key, translated at the boundary
		}
	}
	if line, ok := core.GeneralRulesLine(native.rt.tr, blocks.GeneralIDs); ok {
		fields = append(fields, fld("general_rules_applied", core.StringValue(line)))
	}
	if blocks.WhatIsLeft != "" {
		fields = append(fields, fld("reste_a_faire", core.StringValue(blocks.WhatIsLeft))) //nolint:misspell // internal key, translated at the boundary
	}
	return fields
}
