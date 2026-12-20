// The native read-only governance commands, second part (issue #401): proposals, the decision
// register, candidates, uncertain deliveries and the deliveries report. Write verbs stay with
// Python; `report deliveries` answers natively only in its read-only --reading form.
package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// --- proposal ---

// proposalStateValues are the stored proposal states (`proposal list --state`).
var proposalStateValues = []string{"ouverte", "decidee", "envoyee", "abandonnee"} //nolint:misspell // stored values, shared with Python

// runProposal answers the `proposal` group.
func runProposal(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, proposalGroupDecl())
}

func proposalGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"decide": proposalDecideDecl(),
		"drop":   {internal: "proposition abandonner"}, //nolint:misspell // internal command name, translated at the boundary
		"list": {
			internal: "proposition lister", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{options: []optDecl{
				{flag: "--state", dest: "etat", kind: optChoice, choices: proposalStateValues}, //nolint:misspell // internal dest name
				{flag: "--message", dest: "message", kind: optInt},
				{flag: "--limit", dest: "limite", kind: optInt}, //nolint:misspell // internal dest name
				{flag: "--all", dest: "toutes", kind: optFlag},  //nolint:misspell // internal dest name
			}},
			native: proposalListVerb,
		},
		"show": {
			internal: "proposition voir", //nolint:misspell // internal command name, translated at the boundary
			decl:     commandDecl{positionals: []posDecl{{name: "id", required: true, isInt: true}}},
			native:   proposalShowVerb,
		},
	}
	return groupDecl{object: "proposal", verbs: verbs, order: sortedVerbs(verbs)}
}

// proposalListVerb answers `proposal list` natively.
func proposalListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	sink := &warnSink{}
	result, err := native.db.ProposalList(context.Background(), store.ProposalListOptions{
		State:     v.choice("etat"), //nolint:misspell // internal dest name
		MessageID: int64OptPtr(v, "message"),
		All:       v.flag("toutes"),     //nolint:misspell // internal dest name
		Limit:     v.limitPtr("limite"), //nolint:misspell // internal dest name
		Location:  native.rt.loc,
		Warn:      sink.add,
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Proposals))
	for i, line := range result.Proposals {
		values[i] = proposalLineValue(line)
	}
	data := objectOf(
		fld("propositions", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("tronque", core.BoolValue(result.Truncated)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, sink.lines, wantJSON, stdout, stderr)
}

// proposalLineValue is one proposal of `proposal list`, its overtaken-draft note last when present.
func proposalLineValue(line store.ProposalLine) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("cree_le", core.StringValue(line.CreatedAt)),         //nolint:misspell // internal key, translated at the boundary
		fld("message_id", int64PtrValue(line.MessageID)),         //nolint:misspell // internal key, translated at the boundary
		fld("canal_id", int64PtrValue(line.ChannelID)),           //nolint:misspell // internal key, translated at the boundary
		fld("destinataires", nullableTextValue(line.Recipients)), //nolint:misspell // internal key, translated at the boundary
		fld("action", core.StringValue(line.Action)),
		fld("etat", core.StringValue(line.State)),                  //nolint:misspell // internal key, translated at the boundary
		fld("envoi_calcule", nullableTextValue(line.ComputedSend)), //nolint:misspell // internal key, translated at the boundary
		fld("jugement_auto", nullableTextValue(line.AutoJudgment)), //nolint:misspell // internal key, translated at the boundary
		fld("canal_fil", int64PtrValue(line.ChannelThread)),        //nolint:misspell // internal key, translated at the boundary
		fld("canal_msg", int64PtrValue(line.ChannelMsg)),           //nolint:misspell // internal key, translated at the boundary
	)
	if line.ToNote != nil {
		obj.Set("a_noter", core.StringValue(*line.ToNote)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// proposalShowVerb answers `proposal show` natively.
func proposalShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	id := v.posInt(0)
	result, err := native.db.ProposalShow(context.Background(), id)
	if err != nil {
		if errors.Is(err, store.ErrProposalNotFound) {
			reason := native.rt.tr.T("msg.services_envoi.proposal_not_found", core.IntParam("id", id))     //nolint:misspell // internal message key
			return failCode(native, internal, "proposition_introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	answers := make([]core.Value, len(result.Answers))
	for i, answer := range result.Answers {
		answers[i] = ownerAnswerValue(answer)
	}
	sends := make([]core.Value, len(result.Sends))
	for i, send := range result.Sends {
		sends[i] = proposalSendValue(send)
	}
	message := core.NullValue()
	if result.Message != nil {
		message = proposalMessageValue(*result.Message)
	}
	data := objectOf(
		fld("proposition", proposalProfileValue(result.Proposal)), //nolint:misspell // internal key, translated at the boundary
		fld("reponses", core.ListValue(answers)),                  //nolint:misspell // internal key, translated at the boundary
		fld("envois", core.ListValue(sends)),                      //nolint:misspell // internal key, translated at the boundary
		fld("message", message),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// proposalProfileValue is the full card of a proposal (`proposition voir`), tone check included.
func proposalProfileValue(profile store.ProposalProfile) core.Value {
	return objectOf(
		fld("id", core.IntValue(profile.ID)),
		fld("cree_le", core.StringValue(profile.CreatedAt)),         //nolint:misspell // internal key, translated at the boundary
		fld("message_id", int64PtrValue(profile.MessageID)),         //nolint:misspell // internal key, translated at the boundary
		fld("canal_id", int64PtrValue(profile.ChannelID)),           //nolint:misspell // internal key, translated at the boundary
		fld("destinataires", nullableTextValue(profile.Recipients)), //nolint:misspell // internal key, translated at the boundary
		fld("texte", nullableTextValue(profile.Text)),               //nolint:misspell // internal key, translated at the boundary
		fld("options", nullableTextValue(profile.Options)),
		fld("regle_mode_id", int64PtrValue(profile.RuleID)),               //nolint:misspell // internal key, translated at the boundary
		fld("envoi_calcule", nullableTextValue(profile.ComputedSend)),     //nolint:misspell // internal key, translated at the boundary
		fld("marque_calculee", nullableTextValue(profile.ComputedMark)),   //nolint:misspell // internal key, translated at the boundary
		fld("jugement_auto", nullableTextValue(profile.AutoJudgment)),     //nolint:misspell // internal key, translated at the boundary
		fld("jugement_raison", nullableTextValue(profile.JudgmentReason)), //nolint:misspell // internal key, translated at the boundary
		fld("action", core.StringValue(profile.Action)),
		fld("canal_fil", int64PtrValue(profile.ChannelThread)), //nolint:misspell // internal key, translated at the boundary
		fld("canal_msg", int64PtrValue(profile.ChannelMsg)),    //nolint:misspell // internal key, translated at the boundary
		fld("etat", core.StringValue(profile.State)),           //nolint:misspell // internal key, translated at the boundary
		fld("tone_check", rawJSONValue(profile.ToneCheck)),
	)
}

// ownerAnswerValue is one answer of the owner to a proposal.
func ownerAnswerValue(answer store.OwnerAnswer) core.Value {
	return objectOf(
		fld("id", core.IntValue(answer.ID)),
		fld("cree_le", core.StringValue(answer.CreatedAt)),      //nolint:misspell // internal key, translated at the boundary
		fld("proposition_id", int64PtrValue(answer.ProposalID)), //nolint:misspell // internal key, translated at the boundary
		fld("reponse", core.StringValue(answer.Answer)),         //nolint:misspell // internal key, translated at the boundary
		fld("texte_final", nullableTextValue(answer.FinalText)), //nolint:misspell // internal key, translated at the boundary
		fld("parole_id", int64PtrValue(answer.ApprovalID)),      //nolint:misspell // internal key, translated at the boundary
		fld("verdict", core.StringValue(answer.Verdict)),
		fld("remarque", nullableTextValue(answer.Remark)), //nolint:misspell // internal key, translated at the boundary
	)
}

// proposalSendValue is one send tied to a proposal, as stored.
func proposalSendValue(send store.ProposalSend) core.Value {
	return objectOf(
		fld("id", core.IntValue(send.ID)),
		fld("cree_le", core.StringValue(send.CreatedAt)),       //nolint:misspell // internal key, translated at the boundary
		fld("proposition_id", int64PtrValue(send.ProposalID)),  //nolint:misspell // internal key, translated at the boundary
		fld("message_id", int64PtrValue(send.MessageID)),       //nolint:misspell // internal key, translated at the boundary
		fld("canal_id", int64PtrValue(send.ChannelID)),         //nolint:misspell // internal key, translated at the boundary
		fld("ref_message", nullableTextValue(send.MessageRef)), //nolint:misspell // internal key, translated at the boundary
		fld("mode", core.StringValue(send.Mode)),
		fld("marque", nullableTextValue(send.Mark)),      //nolint:misspell // internal key, translated at the boundary
		fld("mandat_id", int64PtrValue(send.MandateID)),  //nolint:misspell // internal key, translated at the boundary
		fld("regle_mode_id", int64PtrValue(send.RuleID)), //nolint:misspell // internal key, translated at the boundary
		fld("parole_id", int64PtrValue(send.ApprovalID)), //nolint:misspell // internal key, translated at the boundary
		fld("taille", int64PtrValue(send.Size)),          //nolint:misspell // internal key, translated at the boundary
		fld("http", int64PtrValue(send.Http)),
		fld("le", core.StringValue(send.At)),        //nolint:misspell // internal key, translated at the boundary
		fld("simule", intBoolValue(send.Simulated)), //nolint:misspell // internal key, translated at the boundary
		fld("type", core.StringValue(send.Type)),
		fld("evenement_id", int64PtrValue(send.EventID)), //nolint:misspell // internal key, translated at the boundary
		fld("operation", nullableTextValue(send.Operation)),
		fld("cle_agenda", nullableTextValue(send.AgendaKey)), //nolint:misspell // internal key, translated at the boundary
		fld("cle_mail", nullableTextValue(send.MailKey)),     //nolint:misspell // internal key, translated at the boundary
		fld("compte_id", int64PtrValue(send.AccountID)),      //nolint:misspell // internal key, translated at the boundary
		fld("espace_id", int64PtrValue(send.SpaceID)),        //nolint:misspell // internal key, translated at the boundary
	)
}

// proposalMessageValue is the message a proposal answers, as shown.
func proposalMessageValue(message store.ProposalMessageBrief) core.Value {
	return objectOf(
		fld("id", core.IntValue(message.ID)),
		fld("canal_id", int64PtrValue(message.ChannelID)),     //nolint:misspell // internal key, translated at the boundary
		fld("auteur_nom", nullableTextValue(message.Author)),  //nolint:misspell // internal key, translated at the boundary
		fld("recu_le", nullableTextValue(message.ReceivedAt)), //nolint:misspell // internal key, translated at the boundary
		fld("objet", nullableTextValue(message.Subject)),      //nolint:misspell // internal key, translated at the boundary
		fld("statut", core.StringValue(message.Status)),       //nolint:misspell // internal key, translated at the boundary
	)
}

// --- register, candidates, delivery, report ---

// registerJudgmentValues are the stored automatic-send judgments (`register show --judgment`).
var registerJudgmentValues = []string{"oui", "non"} //nolint:misspell // stored values, shared with Python

// registerVerdictValues are the stored register verdicts (`register show --verdict`).
var registerVerdictValues = []string{"juste", "a_tort_prudent", "a_tort_audacieux", "a_constater"} //nolint:misspell // stored values, shared with Python

// registerActionValues are the stored register actions (`register show --action`).
var registerActionValues = []string{"rien", "propose", "envoye"} //nolint:misspell // stored values, shared with Python

// runRegister answers the `register` group.
func runRegister(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, registerGroupDecl())
}

func registerGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"note": registerNoteDecl(),
		"show": {
			internal: "registre voir", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{options: []optDecl{
				{flag: "--message", dest: "message", kind: optInt},
				{flag: "--judgment", dest: "jugement", kind: optChoice, choices: registerJudgmentValues}, //nolint:misspell // internal dest name
				{flag: "--verdict", dest: "verdict", kind: optChoice, choices: registerVerdictValues},    //nolint:misspell // internal dest name
				{flag: "--action", dest: "action", kind: optChoice, choices: registerActionValues},       //nolint:misspell // internal dest name
				{flag: "--limit", dest: "limite", kind: optInt},                                          //nolint:misspell // internal dest name
			}},
			native: registerShowVerb,
		},
		"summary": {
			internal: "registre bilan", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{options: []optDecl{
				{flag: "--week", dest: "semaine", kind: optFlag}, //nolint:misspell // internal dest name
			}},
			native: registerSummaryVerb,
		},
	}
	return groupDecl{object: "register", verbs: verbs, order: sortedVerbs(verbs)}
}

// registerShowVerb answers `register show` natively.
func registerShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	sink := &warnSink{}
	result, err := native.db.RegisterShow(context.Background(), store.RegisterShowOptions{
		MessageID:    int64OptPtr(v, "message"),
		AutoJudgment: v.choice("jugement"), //nolint:misspell // internal dest name
		Verdict:      v.choice("verdict"),  //nolint:misspell // internal dest name
		Action:       v.choice("action"),   //nolint:misspell // internal dest name
		Limit:        v.limitPtr("limite"), //nolint:misspell // internal dest name
		Warn:         sink.add,
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Lines))
	for i, line := range result.Lines {
		values[i] = registerLineValue(line)
	}
	data := objectOf(
		fld("lignes", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("tronque", core.BoolValue(result.Truncated)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, sink.lines, wantJSON, stdout, stderr)
}

// registerLineValue is one line of the decision log (`register show`).
func registerLineValue(line store.RegisterLine) core.Value {
	return objectOf(
		fld("proposition_id", core.IntValue(line.ProposalID)),          //nolint:misspell // internal key, translated at the boundary
		fld("cree_le", core.StringValue(line.CreatedAt)),               //nolint:misspell // internal key, translated at the boundary
		fld("message_id", int64PtrValue(line.MessageID)),               //nolint:misspell // internal key, translated at the boundary
		fld("canal_id", int64PtrValue(line.ChannelID)),                 //nolint:misspell // internal key, translated at the boundary
		fld("destinataires", nullableTextValue(line.Recipients)),       //nolint:misspell // internal key, translated at the boundary
		fld("jugement_auto", nullableTextValue(line.AutoJudgment)),     //nolint:misspell // internal key, translated at the boundary
		fld("jugement_raison", nullableTextValue(line.JudgmentReason)), //nolint:misspell // internal key, translated at the boundary
		fld("action", core.StringValue(line.Action)),
		fld("envoi_calcule", nullableTextValue(line.ComputedSend)), //nolint:misspell // internal key, translated at the boundary
		fld("reponse", nullableTextValue(line.Answer)),             //nolint:misspell // internal key, translated at the boundary
		fld("verdict", nullableTextValue(line.Verdict)),
		fld("remarque", nullableTextValue(line.Remark)),            //nolint:misspell // internal key, translated at the boundary
		fld("parole_reponse", int64PtrValue(line.ApprovalAnswer)),  //nolint:misspell // internal key, translated at the boundary
		fld("personne_id", int64PtrValue(line.PersonID)),           //nolint:misspell // internal key, translated at the boundary
		fld("sujet_id", int64PtrValue(line.TopicID)),               //nolint:misspell // internal key, translated at the boundary
		fld("personne", nullableTextValue(line.Person)),            //nolint:misspell // internal key, translated at the boundary
		fld("sujet", nullableTextValue(line.Topic)),                //nolint:misspell // internal key, translated at the boundary
		fld("canal", nullableTextValue(line.Channel)),              //nolint:misspell // internal key, translated at the boundary
		fld("texte_propose", nullableTextValue(line.ProposedText)), //nolint:misspell // internal key, translated at the boundary
	)
}

// registerSummaryVerb answers `register summary` natively.
func registerSummaryVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.RegisterSummary(context.Background(), store.RegisterSummaryOptions{
		Week: v.flag("semaine"), //nolint:misspell // internal dest name
		Now:  nowISO(native),
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Lines))
	for i, line := range result.Lines {
		values[i] = registerSummaryLineValue(line)
	}
	data := objectOf(
		fld("depuis", nullableTextValue(result.Since)),                   //nolint:misspell // internal key, translated at the boundary
		fld("lignes", core.ListValue(values)),                            //nolint:misspell // internal key, translated at the boundary
		fld("total_lignes", core.IntValue(int64(result.TotalLines))),     //nolint:misspell // internal key, translated at the boundary
		fld("envois_automatiques", core.IntValue(result.AutomaticSends)), //nolint:misspell // internal key, translated at the boundary
		fld("note", core.StringValue(result.Note)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// registerSummaryLineValue is one person-by-topic line of the register summary.
func registerSummaryLineValue(line store.RegisterSummaryLine) core.Value {
	accuracy := core.NullValue()
	if line.Accuracy != nil {
		accuracy = core.FloatValue(*line.Accuracy)
	}
	return objectOf(
		fld("personne_id", int64PtrValue(line.PersonID)), //nolint:misspell // internal key, translated at the boundary
		fld("sujet_id", int64PtrValue(line.TopicID)),     //nolint:misspell // internal key, translated at the boundary
		fld("personne", nullableTextValue(line.Person)),  //nolint:misspell // internal key, translated at the boundary
		fld("sujet", nullableTextValue(line.Topic)),      //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(line.Total)),
		fld("sans_action", core.IntValue(line.NoAction)),            //nolint:misspell // internal key, translated at the boundary
		fld("proposees", core.IntValue(line.Proposed)),              //nolint:misspell // internal key, translated at the boundary
		fld("envoyees", core.IntValue(line.Sent)),                   //nolint:misspell // internal key, translated at the boundary
		fld("decidees", core.IntValue(line.Decided)),                //nolint:misspell // internal key, translated at the boundary
		fld("justes", core.IntValue(line.Right)),                    //nolint:misspell // internal key, translated at the boundary
		fld("a_tort_prudent", core.IntValue(line.WrongTooCautious)), //nolint:misspell // internal key, translated at the boundary
		fld("a_tort_audacieux", core.IntValue(line.WrongTooBold)),   //nolint:misspell // internal key, translated at the boundary
		fld("a_constater", core.IntValue(line.ToObserve)),           //nolint:misspell // internal key, translated at the boundary
		fld("justesse", accuracy),                                   //nolint:misspell // internal key, translated at the boundary
	)
}

// runCandidates answers the bare `candidates` command.
func runCandidates(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runBare(argv, req, prog0, stdout, stderr, verbDecl{
		internal: "candidats", //nolint:misspell // internal command name, translated at the boundary
		native:   candidatesVerb,
	})
}

// candidatesVerb answers `candidates` natively.
func candidatesVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.Candidates(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("candidats", core.ListValue(candidateLineValues(result.Candidates))), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("note", core.StringValue(result.Note)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// runDelivery answers the `delivery` group.
func runDelivery(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, deliveryGroupDecl())
}

func deliveryGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"resolve": deliveryResolveDecl(),
		"uncertain": {
			internal: "envoi incertains", //nolint:misspell // internal command name, translated at the boundary
			native:   deliveryUncertainVerb,
		},
	}
	return groupDecl{object: "delivery", verbs: verbs, order: sortedVerbs(verbs)}
}

// deliveryUncertainVerb answers `delivery uncertain` natively.
func deliveryUncertainVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.UncertainDeliveries(context.Background(), native.rt.loc)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Uncertain))
	for i, line := range result.Uncertain {
		values[i] = uncertainSendValue(line)
	}
	data := objectOf(
		fld("incertains", core.ListValue(values)),          //nolint:misspell // internal key, translated at the boundary
		fld("conduite", core.StringValue(result.Guidance)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// uncertainSendValue is one send reservation with an unknown outcome.
func uncertainSendValue(line store.UncertainSend) core.Value {
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("type", core.StringValue(line.Type)),
		fld("operation", nullableTextValue(line.Operation)),
		fld("evenement_id", int64PtrValue(line.EventID)),      //nolint:misspell // internal key, translated at the boundary
		fld("proposition_id", int64PtrValue(line.ProposalID)), //nolint:misspell // internal key, translated at the boundary
		fld("message_id", int64PtrValue(line.MessageID)),      //nolint:misspell // internal key, translated at the boundary
		fld("canal_id", int64PtrValue(line.ChannelID)),        //nolint:misspell // internal key, translated at the boundary
		fld("mode", core.StringValue(line.Mode)),
		fld("marque", nullableTextValue(line.Mark)),            //nolint:misspell // internal key, translated at the boundary
		fld("taille", int64PtrValue(line.Size)),                //nolint:misspell // internal key, translated at the boundary
		fld("canal", nullableTextValue(line.Channel)),          //nolint:misspell // internal key, translated at the boundary
		fld("ref_externe", core.StringValue(line.ExternalRef)), //nolint:misspell // internal key, translated at the boundary
		fld("le_paris", nullableTextValue(line.AtLocal)),       //nolint:misspell // internal key, translated at the boundary
	)
}

// runReport answers the `report` group.
func runReport(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, reportGroupDecl())
}

func reportGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"deliveries": {
			internal: "compte-rendu envois", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{options: []optDecl{
				{flag: "--reading", dest: "lecture", kind: optFlag}, //nolint:misspell // internal dest name
			}},
			native: reportDeliveriesVerb,
		},
	}
	return groupDecl{object: "report", verbs: verbs, order: sortedVerbs(verbs)}
}

// reportDeliveriesVerb answers `report deliveries` natively: the unreported automatic sends, marked as reported
// unless `--reading` asks for the list alone.
func reportDeliveriesVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.UnreportedAutoDeliveries(context.Background(), native.rt.loc)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	reading := v.flag("lecture") //nolint:misspell // internal dest name
	if !reading {
		ids := make([]int64, len(result.Unreported))
		for i, line := range result.Unreported {
			ids[i] = line.ID
		}
		if err := native.db.MarkDeliveriesReported(context.Background(), ids); err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
	}
	values := make([]core.Value, len(result.Unreported))
	for i, line := range result.Unreported {
		values[i] = unreportedSendValue(line)
	}
	data := objectOf(
		fld("non_rapportes", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("marques_rapportes", core.BoolValue(!reading)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// unreportedSendValue is one automatic send not yet reported to the owner.
func unreportedSendValue(line store.UnreportedSend) core.Value {
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("le", core.StringValue(line.At)),                   //nolint:misspell // internal key, translated at the boundary
		fld("mandat_id", int64PtrValue(line.MandateID)),        //nolint:misspell // internal key, translated at the boundary
		fld("canal_id", int64PtrValue(line.ChannelID)),         //nolint:misspell // internal key, translated at the boundary
		fld("message_id", int64PtrValue(line.MessageID)),       //nolint:misspell // internal key, translated at the boundary
		fld("marque", nullableTextValue(line.Mark)),            //nolint:misspell // internal key, translated at the boundary
		fld("taille", int64PtrValue(line.Size)),                //nolint:misspell // internal key, translated at the boundary
		fld("ref_message", nullableTextValue(line.MessageRef)), //nolint:misspell // internal key, translated at the boundary
		fld("simule", intBoolValue(line.Simulated)),            //nolint:misspell // internal key, translated at the boundary
		fld("http", int64PtrValue(line.Http)),
		fld("canal", nullableTextValue(line.Channel)),            //nolint:misspell // internal key, translated at the boundary
		fld("mandat", nullableTextValue(line.Mandate)),           //nolint:misspell // internal key, translated at the boundary
		fld("supervision", nullableTextValue(line.Supervision)),  //nolint:misspell // internal key, translated at the boundary
		fld("destinataires", nullableTextValue(line.Recipients)), //nolint:misspell // internal key, translated at the boundary
		fld("texte", nullableTextValue(line.Text)),               //nolint:misspell // internal key, translated at the boundary
		fld("le_paris", nullableTextValue(line.AtLocal)),         //nolint:misspell // internal key, translated at the boundary
	)
}
