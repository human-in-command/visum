// The native read-only governance commands (issue #401): approvals, the send mode and matrix,
// mandates, the automatic-send switch and phase, pre-flights, proposals, the decision register,
// candidates, uncertain deliveries and the deliveries report. The approval and mandate writes are
// native since #408 (write_approval.go, write_mandate*.go); the other write verbs stay with Python;
// `report deliveries` answers natively only in its read-only --reading form, the marking form
// staying with Python.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// defaultMarkOf is the configured default mark, as the welcome and to-handle reads receive it.
func defaultMarkOf(native nativeRead) string {
	return native.rt.conf.Opt("general", "marque_defaut") //nolint:misspell // section and key names, shared with Python
}

// textOptPtr is an optional text option as a pointer, nil when it never stood.
func textOptPtr(v *leafValues, dest string) *string {
	if !v.has(dest) {
		return nil
	}
	value := v.text(dest)
	return &value
}

// int64OptPtr is an optional integer option as an int64 pointer, nil when it never stood.
func int64OptPtr(v *leafValues, dest string) *int64 {
	n, ok := v.intValue(dest)
	if !ok {
		return nil
	}
	return &n
}

// intBoolValue is a stored 0/1 flag as the reference answers it: an integer, not a boolean.
func intBoolValue(flag bool) core.Value {
	if flag {
		return core.IntValue(1)
	}
	return core.IntValue(0)
}

// rawJSONValue is a stored JSON text as a value, null when there is none. The store only hands
// back validated JSON, so an unreadable text reads null rather than failing the answer.
func rawJSONValue(raw json.RawMessage) core.Value {
	if len(raw) == 0 {
		return core.NullValue()
	}
	var value core.Value
	if err := value.UnmarshalJSON(raw); err != nil {
		return core.NullValue()
	}
	return value
}

// --- approval ---

// approvalListLeaf is `approval list`.
func approvalListLeaf() verbDecl {
	return verbDecl{
		internal: "parole lister", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--status", dest: "statut", kind: optChoice, choices: core.ApprovalCheckStatuses, help: "arg.statut"}, //nolint:misspell // internal dest name
			{flag: "--limit", dest: "limite", kind: optInt, help: "arg.limite"},                                          //nolint:misspell // internal dest name
		}},
		native: approvalListVerb,
	}
}

// approvalListVerb answers `approval list` natively.
func approvalListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	sink := &warnSink{}
	result, err := native.db.ApprovalList(context.Background(), store.ApprovalListOptions{
		Status: v.choice("statut"),   //nolint:misspell // internal dest name
		Limit:  v.limitPtr("limite"), //nolint:misspell // internal dest name
		Warn:   sink.add,
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Approvals))
	for i, line := range result.Approvals {
		values[i] = approvalLineValue(line)
	}
	data := objectOf(
		fld("paroles", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("tronque", core.BoolValue(result.Truncated)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, sink.lines, wantJSON, stdout, stderr)
}

// approvalLineValue is one recorded approval (`parole lister`).
func approvalLineValue(line store.ApprovalLine) core.Value {
	return objectOf(
		fld("id", core.IntValue(line.ID)),
		fld("cree_le", core.StringValue(line.CreatedAt)),        //nolint:misspell // internal key, translated at the boundary
		fld("canal_fil", core.IntValue(line.ChannelThread)),     //nolint:misspell // internal key, translated at the boundary
		fld("canal_msg", core.IntValue(line.ChannelMsg)),        //nolint:misspell // internal key, translated at the boundary
		fld("auteur", nullableTextValue(line.Author)),           //nolint:misspell // internal key, translated at the boundary
		fld("dite_le", nullableTextValue(line.StatedAt)),        //nolint:misspell // internal key, translated at the boundary
		fld("citation", nullableTextValue(line.Citation)),       //nolint:misspell // internal key, translated at the boundary
		fld("statut_verif", core.StringValue(line.CheckStatus)), //nolint:misspell // internal key, translated at the boundary
		fld("verifiee_le", nullableTextValue(line.VerifiedAt)),  //nolint:misspell // internal key, translated at the boundary
		fld("source", core.StringValue(line.Source)),
		fld("ref_externe", nullableTextValue(line.ExternalRef)), //nolint:misspell // internal key, translated at the boundary
	)
}

// --- mode ---

// modeMatrixLeaf is `mode matrix`.
func modeMatrixLeaf() verbDecl {
	return verbDecl{
		internal: "mode matrice", //nolint:misspell // internal command name, translated at the boundary
		native:   modeMatrixVerb,
	}
}

// modeShowLeaf is `mode show`.
func modeShowLeaf() verbDecl {
	return verbDecl{
		internal: "mode voir", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--channel", dest: "canal", kind: optText, help: "arg.canal"},                                                   //nolint:misspell // internal dest name
			{flag: "--channel-type", dest: "canal_type", kind: optChoice, choices: core.StyleChannelTypes, help: "arg.canal-type"}, //nolint:misspell // internal dest name
			{flag: "--person", dest: "personne", kind: optText, help: "arg.personne"},                                              //nolint:misspell // internal dest name
			{flag: "--topic", dest: "sujet", kind: optText, help: "arg.sujet"},                                                     //nolint:misspell // internal dest name
		}},
		native: modeShowVerb,
	}
}

// modeEntityFailure maps a refused reference of `mode show` to its catalogue refusal.
func modeEntityFailure(native nativeRead, internal string, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	var refusal *store.GovernanceEntityError
	if errors.As(err, &refusal) {
		genreKey := map[string]string{ //nolint:misspell // internal kind names, shared with Python
			"channel": "msg.services_regles.kind_channel",
			"person":  "msg.services_regles.kind_person",
			"topic":   "msg.services_regles.kind_topic",
		}[refusal.Kind]
		candidates := refusal.Candidates
		if !refusal.Ambiguous {
			candidates = nil
		}
		failure := entityRefusal(native, genreKey, refusal.Ref, candidates)
		if refusal.Kind == "topic" {
			return writeFailure(internal, &core.AppError{Code: failure.code, Reason: failure.reason, Fix: reachTopicFix(native)},
				native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
		}
		return failCode(native, internal, failure.code, failure.reason, wantJSON, stdout, stderr)
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}

// modeShowVerb answers `mode show` natively.
func modeShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	// a key with a reach reads the mode of a conversation it holds, never the matrix through a person or a topic (#911)
	if native.db.Reach() != nil && !v.has("canal") { //nolint:misspell // internal dest name
		err := core.OutsideReachError(native.rt.tr.T("msg.client_key.mode_show_conversation"))
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	sink := &warnSink{}
	result, err := native.db.ModeShow(context.Background(), store.ModeShowOptions{
		Channel:     textOptPtr(v, "canal"),      //nolint:misspell // internal dest name
		ChannelType: textOptPtr(v, "canal_type"), //nolint:misspell // internal dest name
		Person:      textOptPtr(v, "personne"),   //nolint:misspell // internal dest name
		Topic:       textOptPtr(v, "sujet"),      //nolint:misspell // internal dest name
		DefaultMark: defaultMarkOf(native),
		Now:         nowISO(native),
		Warn:        sink.add,
	})
	if err != nil {
		return modeEntityFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	contacts := make([]core.Value, len(result.Context.Interlocutors))
	for i, who := range result.Context.Interlocutors {
		contacts[i] = objectOf(
			fld("personne_id", int64PtrValue(who.PersonID)), //nolint:misspell // internal key, translated at the boundary
			fld("groupes", int64ListValue(who.Groups)),      //nolint:misspell // internal key, translated at the boundary
		)
	}
	data := objectOf(
		fld("mode", sendModeValue(result.Mode)),
		fld("contexte", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("canal_id", int64PtrValue(result.Context.ChannelID)),         //nolint:misspell // internal key, translated at the boundary
			fld("canal_type", nullableTextValue(result.Context.ChannelType)), //nolint:misspell // internal key, translated at the boundary
			fld("sujet_id", int64PtrValue(result.Context.TopicID)),           //nolint:misspell // internal key, translated at the boundary
			fld("interlocuteurs", core.ListValue(contacts)),                  //nolint:misspell // internal key, translated at the boundary
		)),
		fld("canal", nullableTextValue(result.Channel)),   //nolint:misspell // internal key, translated at the boundary
		fld("personne", nullableTextValue(result.Person)), //nolint:misspell // internal key, translated at the boundary
		fld("sujet", nullableTextValue(result.Topic)),     //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, sink.lines, wantJSON, stdout, stderr)
}

// sendModeValue is one resolved send mode (`mode voir`), with its owner-agreement sentence last,
// as the reference appends it.
func sendModeValue(mode core.SendMode) core.Value {
	obj := core.NewOrderedObject(
		fld("envoi", core.StringValue(mode.Send)),                             //nolint:misspell // internal key, translated at the boundary
		fld("marque", core.StringValue(mode.Mark)),                            //nolint:misspell // internal key, translated at the boundary
		fld("texte_marque", nullableTextValue(mode.MarkedText)),               //nolint:misspell // internal key, translated at the boundary
		fld("regle_mode_id", int64PtrValue(mode.RuleID)),                      //nolint:misspell // internal key, translated at the boundary
		fld("mandat_id", int64PtrValue(mode.MandateID)),                       //nolint:misspell // internal key, translated at the boundary
		fld("sujet_id", int64PtrValue(mode.TopicID)),                          //nolint:misspell // internal key, translated at the boundary
		fld("sans_sujet", core.BoolValue(mode.WithoutTopic)),                  //nolint:misspell // internal key, translated at the boundary
		fld("explication", stringListValue(mode.Explanation)),                 //nolint:misspell // internal key, translated at the boundary
		fld("engagement_regle_mode_id", int64PtrValue(mode.CommitmentRuleID)), //nolint:misspell // internal key, translated at the boundary
		fld("engagement_mandat_id", int64PtrValue(mode.CommitmentMandateID)),  //nolint:misspell // internal key, translated at the boundary
	)
	if mode.OnOwnerAgreement != "" {
		obj.Set("sur_accord", core.StringValue(mode.OnOwnerAgreement)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// modeMatrixVerb answers `mode matrix` natively.
func modeMatrixVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.ModeMatrix(context.Background(), store.ModeMatrixOptions{
		Now:         nowISO(native),
		DefaultMark: defaultMarkOf(native),
		Location:    native.rt.loc,
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Lines))
	for i, line := range result.Lines {
		values[i] = matrixLineValue(line)
	}
	data := objectOf(
		fld("lignes", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("defaut_si_aucune_regle", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("envoi", core.StringValue(result.DefaultIfNoRule.Send)),  //nolint:misspell // internal key, translated at the boundary
			fld("marque", core.StringValue(result.DefaultIfNoRule.Mark)), //nolint:misspell // internal key, translated at the boundary
		)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// matrixLineValue is one line of `mode matrix`, its group members last when it names a group.
func matrixLineValue(line store.MatrixLine) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("envoi", core.StringValue(line.Send)),                 //nolint:misspell // internal key, translated at the boundary
		fld("marque", core.StringValue(line.Mark)),                //nolint:misspell // internal key, translated at the boundary
		fld("texte_marque", nullableTextValue(line.MarkedText)),   //nolint:misspell // internal key, translated at the boundary
		fld("mandat_id", int64PtrValue(line.MandateID)),           //nolint:misspell // internal key, translated at the boundary
		fld("mandat_titre", nullableTextValue(line.MandateTitle)), //nolint:misspell // internal key, translated at the boundary
		fld("defaut_systeme", intBoolValue(line.SystemDefault)),   //nolint:misspell // internal key, translated at the boundary
		fld("canal", nullableTextValue(line.Channel)),             //nolint:misspell // internal key, translated at the boundary
		fld("canal_type", nullableTextValue(line.ChannelType)),    //nolint:misspell // internal key, translated at the boundary
		fld("personne", nullableTextValue(line.Person)),           //nolint:misspell // internal key, translated at the boundary
		fld("groupe", nullableTextValue(line.Group)),              //nolint:misspell // internal key, translated at the boundary
		fld("sujet", nullableTextValue(line.Topic)),               //nolint:misspell // internal key, translated at the boundary
	)
	if line.GroupMembers != nil {
		obj.Set("membres", stringListValue(line.GroupMembers)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// --- mandate ---

// mandateListLeaf is `mandate list`.
func mandateListLeaf() verbDecl {
	return verbDecl{
		internal: "mandat lister", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--all", dest: "tous", kind: optFlag, help: "arg.toutes"}, //nolint:misspell // internal dest name
		}},
		native: mandateListVerb,
	}
}

// mandateSuggestionsLeaf is `mandate suggestions`.
func mandateSuggestionsLeaf() verbDecl {
	return verbDecl{
		internal: "mandat suggestions", //nolint:misspell // internal command name, translated at the boundary
		native:   mandateSuggestionsVerb,
	}
}

// mandateListVerb answers `mandate list` natively.
func mandateListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	sink := &warnSink{}
	result, err := native.db.MandateList(context.Background(), store.MandateListOptions{
		All:      v.flag("tous"), //nolint:misspell // internal dest name
		Now:      nowISO(native),
		Location: native.rt.loc,
		Warn:     sink.add,
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Mandates))
	for i, line := range result.Mandates {
		values[i] = mandateLineValue(line)
	}
	data := objectOf(
		fld("mandats", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("a_revoir", int64ListValue(result.ToReview)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, sink.lines, wantJSON, stdout, stderr)
}

// mandateLineValue is one mandate of `mandate list`, expiry and review as the reference adds them.
func mandateLineValue(line store.MandateLine) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("cree_le", core.StringValue(line.CreatedAt)),            //nolint:misspell // internal key, translated at the boundary
		fld("titre", core.StringValue(line.Title)),                  //nolint:misspell // internal key, translated at the boundary
		fld("texte", nullableTextValue(line.Text)),                  //nolint:misspell // internal key, translated at the boundary
		fld("origine", core.StringValue(line.Origin)),               //nolint:misspell // internal key, translated at the boundary
		fld("etat", core.StringValue(line.State)),                   //nolint:misspell // internal key, translated at the boundary
		fld("parole_id", int64PtrValue(line.ApprovalID)),            //nolint:misspell // internal key, translated at the boundary
		fld("actif_du", nullableTextValue(line.ActiveFrom)),         //nolint:misspell // internal key, translated at the boundary
		fld("expire_le", nullableTextValue(line.ExpiresAt)),         //nolint:misspell // internal key, translated at the boundary
		fld("supervision", core.StringValue(line.Supervision)),      //nolint:misspell // internal key, translated at the boundary
		fld("justification", nullableTextValue(line.Justification)), //nolint:misspell // internal key, translated at the boundary
		fld("ticket", nullableTextValue(line.Ticket)),               //nolint:misspell // internal key, translated at the boundary
		fld("engagement", intBoolValue(line.Commitment)),            //nolint:misspell // internal key, translated at the boundary
	)
	lines := make([]core.Value, len(line.Lines))
	for i, rule := range line.Lines {
		lines[i] = mandateRuleLineValue(rule)
	}
	if line.ComputedExpiry {
		obj.Set("expire_calcule", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("expire_paris", nullableTextValue(line.ExpiresLocal)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("client_key", mandateKeyValue(line.KeyID, line.KeyLabel))
	obj.Set("lignes", core.ListValue(lines)) //nolint:misspell // internal key, translated at the boundary
	if line.LastReview != nil {
		obj.Set("derniere_revue", core.StringValue(*line.LastReview)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.ToReview {
		obj.Set("a_revoir", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// mandateRuleLineValue is one matrix rule of a mandate, its group and members appended last.
func mandateRuleLineValue(line store.MandateRuleLine) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("cree_le", core.StringValue(line.CreatedAt)),        //nolint:misspell // internal key, translated at the boundary
		fld("mandat_id", int64PtrValue(line.MandateID)),         //nolint:misspell // internal key, translated at the boundary
		fld("canal_id", int64PtrValue(line.ChannelID)),          //nolint:misspell // internal key, translated at the boundary
		fld("canal_type", nullableTextValue(line.ChannelType)),  //nolint:misspell // internal key, translated at the boundary
		fld("personne_id", int64PtrValue(line.PersonID)),        //nolint:misspell // internal key, translated at the boundary
		fld("groupe_id", int64PtrValue(line.GroupID)),           //nolint:misspell // internal key, translated at the boundary
		fld("sujet_id", int64PtrValue(line.TopicID)),            //nolint:misspell // internal key, translated at the boundary
		fld("envoi", core.StringValue(line.Send)),               //nolint:misspell // internal key, translated at the boundary
		fld("marque", core.StringValue(line.Mark)),              //nolint:misspell // internal key, translated at the boundary
		fld("texte_marque", nullableTextValue(line.MarkedText)), //nolint:misspell // internal key, translated at the boundary
		fld("defaut_systeme", intBoolValue(line.SystemDefault)), //nolint:misspell // internal key, translated at the boundary
		fld("compte_id", int64PtrValue(line.AccountID)),         //nolint:misspell // internal key, translated at the boundary
		fld("espace_id", int64PtrValue(line.SpaceID)),           //nolint:misspell // internal key, translated at the boundary
		fld("outil", nullableTextValue(line.Tool)),              //nolint:misspell // internal key, translated at the boundary
	)
	if line.GroupID != nil {
		obj.Set("groupe", nullableTextValue(line.Group))       //nolint:misspell // internal key, translated at the boundary
		obj.Set("membres", stringListValue(line.GroupMembers)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// mandateSuggestionsVerb answers `mandate suggestions` natively.
func mandateSuggestionsVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.MandateSuggestions(context.Background(), store.MandateSuggestionsOptions{
		Now:         nowISO(native),
		DefaultMark: defaultMarkOf(native),
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := candidateLineValues(result.Candidates)
	data := objectOf(
		fld("candidats", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("note", core.StringValue(result.Note)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// candidateLineValues are candidate figures, each with its current mode when the read resolved one.
func candidateLineValues(lines []store.CandidateLine) []core.Value {
	values := make([]core.Value, len(lines))
	for i, line := range lines {
		obj := core.NewOrderedObject(
			fld("canal_id", int64PtrValue(line.ChannelID)),                     //nolint:misspell // internal key, translated at the boundary
			fld("personne_id", int64PtrValue(line.PersonID)),                   //nolint:misspell // internal key, translated at the boundary
			fld("sujet_id", int64PtrValue(line.TopicID)),                       //nolint:misspell // internal key, translated at the boundary
			fld("propositions", core.IntValue(line.Proposals)),                 //nolint:misspell // internal key, translated at the boundary
			fld("validees_telles_quelles", core.IntValue(line.ValidatedAsIs)),  //nolint:misspell // internal key, translated at the boundary
			fld("validees_sans_engagement", core.IntValue(line.NonCommitting)), //nolint:misspell // internal key, translated at the boundary
			fld("validees_engageantes", core.IntValue(line.Committing)),        //nolint:misspell // internal key, translated at the boundary
			fld("corrigees", core.IntValue(line.Corrected)),                    //nolint:misspell // internal key, translated at the boundary
			fld("refusees", core.IntValue(line.Refused)),                       //nolint:misspell // internal key, translated at the boundary
			fld("justes", core.IntValue(line.Right)),                           //nolint:misspell // internal key, translated at the boundary
			fld("a_tort", core.IntValue(line.Wrong)),                           //nolint:misspell // internal key, translated at the boundary
			fld("derniere", nullableTextValue(line.Last)),                      //nolint:misspell // internal key, translated at the boundary
			fld("canal", nullableTextValue(line.Channel)),                      //nolint:misspell // internal key, translated at the boundary
			fld("canal_type", nullableTextValue(line.ChannelType)),             //nolint:misspell // internal key, translated at the boundary
			fld("personne", nullableTextValue(line.Person)),                    //nolint:misspell // internal key, translated at the boundary
			fld("sujet", nullableTextValue(line.Topic)),                        //nolint:misspell // internal key, translated at the boundary
		)
		if line.CurrentMode != nil {
			obj.Set("mode_actuel", objectOf( //nolint:misspell // internal key, translated at the boundary (names.json)
				fld("envoi", core.StringValue(line.CurrentMode.Send)),       //nolint:misspell // internal key, translated at the boundary
				fld("marque", core.StringValue(line.CurrentMode.Mark)),      //nolint:misspell // internal key, translated at the boundary
				fld("mandat_id", int64PtrValue(line.CurrentMode.MandateID)), //nolint:misspell // internal key, translated at the boundary
			))
		}
		values[i] = core.ObjectValue(obj)
	}
	return values
}

// mandateConfirmLeaf is `mandate confirm`.
func mandateConfirmLeaf() verbDecl {
	return mandateDecideDecl("mandat confirmer", "arg.mandate confirm", "--reason", "raison", "arg.raison", mandateConfirmVerb) //nolint:misspell // internal names, translated at the boundary
}

// mandateRefuseLeaf is `mandate refuse`.
func mandateRefuseLeaf() verbDecl {
	return mandateDecideDecl("mandat refuser", "arg.mandate refuse", "--reason", "raison", "arg.raison", mandateRefuseVerb) //nolint:misspell // internal names, translated at the boundary
}

// mandateReviewLeaf is `mandate review`.
func mandateReviewLeaf() verbDecl {
	return mandateDecideDecl("mandat revoir", "arg.mandate review", "--remark", "remarque", "arg.mandate review.remark", mandateReviewVerb) //nolint:misspell // internal names, translated at the boundary
}

// mandateRevokeLeaf is `mandate revoke`.
func mandateRevokeLeaf() verbDecl {
	return mandateDecideDecl("mandat revoquer", "arg.mandate revoke", "--reason", "raison", "arg.raison", mandateRevokeVerb) //nolint:misspell // internal names, translated at the boundary
}
