// The JSON data objects of the native message readings (issue #402): internal keys in the
// reference order, translated at the output boundary like every native command. The sentence
// blocks the store leaves as ids or flags (quoted cut, attachments to summarise, images, the
// owner-not-in-recipients note, the partial-reading line) are worded here, with the translator.
package main

import (
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// messageSummaryObject is one short message line (`resume_message`), with its preview when
// withPreview holds (the context reading drops it for the whole text).
func messageSummaryObject(line store.MessageSummaryLine, withPreview bool) core.OrderedObject {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("canal", nullableTextValue(line.Channel)),            //nolint:misspell // internal key, translated at the boundary
		fld("canal_type", nullableTextValue(line.ChannelType)),   //nolint:misspell // internal key, translated at the boundary
		fld("auteur", nullableTextValue(line.Author)),            //nolint:misspell // internal key, translated at the boundary
		fld("de_titulaire", core.BoolValue(line.FromOwner)),      //nolint:misspell // internal key, translated at the boundary
		fld("emetteur", nullableTextValue(line.Sender)),          //nolint:misspell // internal key, translated at the boundary
		fld("etiquette", nullableTextValue(line.Label)),          //nolint:misspell // internal key, translated at the boundary
		fld("recu_paris", nullableTextValue(line.ReceivedLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("objet", nullableTextValue(line.Subject)),            //nolint:misspell // internal key, translated at the boundary
	)
	if withPreview {
		obj.Set("apercu", core.StringValue(line.Preview)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("statut", core.StringValue(line.Status))                //nolint:misspell // internal key, translated at the boundary
	obj.Set("urgence", nullableTextValue(line.Urgency))             //nolint:misspell // internal key, translated at the boundary
	obj.Set("pieces", core.BoolValue(line.HasAttachments))          //nolint:misspell // internal key, translated at the boundary
	obj.Set("sujet_id", ptrIntValue(line.TopicID))                  //nolint:misspell // internal key, translated at the boundary
	obj.Set("dossier_id", ptrIntValue(line.CaseID))                 //nolint:misspell // internal key, translated at the boundary
	obj.Set("relance_paris", nullableTextValue(line.FollowUpLocal)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("mode", messageModeValue(line.Mode))
	return obj
}

// messageSummaryValue is one summary with its follow rule and source flag (`_messages_resumes`).
func messageSummaryValue(line store.MessageSummaryLine) core.Value {
	obj := messageSummaryObject(line, true)
	if line.FollowRule != nil {
		obj.Set("regle_suivi", followLineValue(*line.FollowRule)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.SourceRead != nil {
		obj.Set("source_read", core.BoolValue(*line.SourceRead))
	}
	return core.ObjectValue(obj)
}

// messageModeValue is the `mode` resume of one message (`resume_mode`).
func messageModeValue(mode *core.SendMode) core.Value {
	if mode == nil {
		return core.NullValue()
	}
	return objectOf(
		fld("envoi", core.StringValue(mode.Send)),            //nolint:misspell // internal key, translated at the boundary
		fld("marque", core.StringValue(mode.Mark)),           //nolint:misspell // internal key, translated at the boundary
		fld("mandat", int64PtrValue(mode.MandateID)),         //nolint:misspell // internal key, translated at the boundary
		fld("regle_mode", int64PtrValue(mode.ShownRuleID())), //nolint:misspell // internal key, translated at the boundary
		fld("parole", core.NullValue()),                      //nolint:misspell // internal key, translated at the boundary
	)
}

// messageShowValue is the answer of `message show` (`message_voir`): the local view, and the
// `frais` object of the `--fresh` reread when the caller read one (nil otherwise).
func messageShowValue(result store.MessageShowResult, frais *core.Value, native nativeRead) core.Value {
	obj := messageSummaryObject(result.MessageSummaryLine, true)
	obj.Set("edited_at", nullableTextValue(result.EditedLocal))
	if result.FollowRule != nil {
		obj.Set("regle_suivi", followLineValue(*result.FollowRule)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("auteur_mail", nullableTextValue(result.AuthorEmail)) //nolint:misspell // internal key, translated at the boundary
	if result.AuthorPerson == nil {
		obj.Set("auteur_personne", core.NullValue()) //nolint:misspell // internal key, translated at the boundary
	} else {
		obj.Set("auteur_personne", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("id", core.IntValue(result.AuthorPerson.ID)),
			fld("slug", core.StringValue(result.AuthorPerson.Slug)),
			fld("nom", core.StringValue(result.AuthorPerson.Name)), //nolint:misspell // internal key, translated at the boundary
		))
	}
	if result.Recipients != nil {
		obj.Set("destinataires", recipientsValue(result.Recipients, native)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.Mail != nil {
		obj.Set("mail_fields", mailFieldsValue(*result.Mail, native.rt.tr))
	}
	obj.Set("corps_texte", core.StringValue(result.BodyText)) //nolint:misspell // internal key, translated at the boundary
	if result.QuotedCut != nil {
		obj.Set("cite", core.StringValue(native.rt.tr.T("msg.services_etat.quoted", //nolint:misspell // internal key and message key
			core.IntParam("n", int64(result.QuotedCut.WordsRemoved)), core.IntParam("source", result.QuotedCut.SourceID),
			core.IntParam("id", result.ID))))
	}
	if result.NoText {
		obj.Set("sans_texte", core.StringValue(native.rt.tr.T("msg.services_etat.no_text_stored"))) //nolint:misspell // internal key and message key
	}
	if result.Claim != nil {
		obj.Set("claim", claimValue(native, *result.Claim))
	}
	obj.Set("source_class", nullableTextValue(result.SourceClass))
	if result.SourceRead != nil {
		obj.Set("source_read", core.BoolValue(*result.SourceRead))
	}
	if result.EchoOf != nil {
		obj.Set("echo_de", core.IntValue(*result.EchoOf)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("liens", objectOf( //nolint:misspell // internal key, translated at the boundary
		fld("source_message", nullableTextValue(result.Links.MessageRef)),
		fld("source_conversation", nullableTextValue(result.Links.ConversationRef)),
		fld("internet_message", nullableTextValue(result.Links.InternetID)),
	))
	appendAttachmentsValue(&obj, result, native)
	statuses := make([]core.Value, len(result.StatusHistory))
	for i, entry := range result.StatusHistory {
		statuses[i] = objectOf(
			fld("statut", nullableTextValue(entry.Status)), //nolint:misspell // internal key, translated at the boundary
			fld("le", nullableTextValue(entry.At)),         //nolint:misspell // internal key, translated at the boundary
			fld("par", nullableTextValue(entry.By)),        //nolint:misspell // internal key, translated at the boundary
			fld("raison", nullableTextValue(entry.Reason)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("historique_statut", core.ListValue(statuses)) //nolint:misspell // internal key, translated at the boundary
	reactions := make([]core.Value, len(result.Reactions))
	for i, entry := range result.Reactions {
		reactions[i] = objectOf(
			fld("reaction", core.StringValue(entry.Reaction)),  //nolint:misspell // internal key, shared with Python
			fld("nom", nullableTextValue(entry.Name)),          //nolint:misspell // internal key, translated at the boundary
			fld("emetteur", nullableTextValue(entry.Sender)),   //nolint:misspell // internal key, translated at the boundary
			fld("le", nullableTextValue(entry.At)),             //nolint:misspell // internal key, translated at the boundary
			fld("retiree", nullableTextValue(entry.RemovedAt)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("reactions", core.ListValue(reactions))
	obj.Set("discussion", recentConversationValue(result.RecentConversation, native)) //nolint:misspell // internal key, translated at the boundary
	if frais != nil {
		obj.Set("frais", frais.Clone()) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// appendAttachmentsValue sets the pieces block of `message show` in its reference position: the
// list (or null when none is listed), what remains to summarise and the images line.
func appendAttachmentsValue(obj *core.OrderedObject, result store.MessageShowResult, native nativeRead) {
	appendAttachmentsBlock(obj, result.ID, store.MessageAttachments{NotListed: result.AttachmentsNotListed,
		Lines: result.Attachments, ToSummarise: result.ToSummarise, Images: result.ImageAttachments}, native)
}

// appendAttachmentsBlock is the pieces block both `message show` and `attachment list` answer (`_pieces_connues`).
func appendAttachmentsBlock(obj *core.OrderedObject, messageID int64, block store.MessageAttachments, native nativeRead) {
	if block.NotListed {
		obj.Set("pieces", core.NullValue())                                                                          //nolint:misspell // internal key, translated at the boundary
		obj.Set("pieces_non_listees", core.StringValue(native.rt.tr.T("msg.services_memoire.attachments_not_listed", //nolint:misspell // internal key and message key
			core.IntParam("id", messageID))))
		obj.Set("images", core.NullValue())
		return
	}
	pieces := make([]core.Value, len(block.Lines))
	for i, piece := range block.Lines {
		entry := core.NewOrderedObject(
			fld("id", core.IntValue(piece.ID)),
			fld("nom", core.StringValue(piece.Name)), //nolint:misspell // internal key, translated at the boundary
			fld("type", nullableTextValue(piece.Type)),
			fld("taille", ptrIntValue(piece.Size)),               //nolint:misspell // internal key, translated at the boundary
			fld("genre", nullableTextValue(piece.Kind)),          //nolint:misspell // internal key, translated at the boundary
			fld("lue_paris", nullableTextValue(piece.ReadLocal)), //nolint:misspell // internal key, translated at the boundary
		)
		if piece.AgentSummary != nil {
			entry.Set("resume_agent", core.StringValue(*piece.AgentSummary)) //nolint:misspell // internal key, translated at the boundary
		}
		pieces[i] = core.ObjectValue(entry)
	}
	obj.Set("pieces", core.ListValue(pieces)) //nolint:misspell // internal key, translated at the boundary
	if len(block.ToSummarise) > 0 {
		ids := make([]string, len(block.ToSummarise))
		for i, id := range block.ToSummarise {
			ids[i] = int64Text(id)
		}
		obj.Set("a_resumer", core.StringValue(native.rt.tr.T("msg.services_etat.to_summarise", //nolint:misspell // internal message key
			core.IntParam("id", block.ToSummarise[0]), core.StringParam("ids", strings.Join(ids, ", "))))) //nolint:misspell // French locale term shared with Python
	}
	if len(block.Images) == 0 {
		obj.Set("images", core.NullValue())
		return
	}
	commands := make([]string, len(block.Images))
	for i, id := range block.Images {
		commands[i] = native.rt.tr.T("msg.services_etat.read_attachment_cmd", core.IntParam("id", id)) //nolint:misspell // internal message key
	}
	key := "msg.services_etat.images_many"
	if len(block.Images) == 1 {
		key = "msg.services_etat.images_one"
	}
	obj.Set("images", core.StringValue(native.rt.tr.T(key,
		core.IntParam("n", int64(len(block.Images))), core.StringParam("commandes", strings.Join(commands, ", "))))) //nolint:misspell // French locale term shared with Python
}

// int64Text is a decimal id as written in a sentence.
func int64Text(id int64) string {
	return strconv.FormatInt(id, 10)
}

// recipientsValue is the stored recipients of a mail (`destinataires_mail`).
func recipientsValue(recipients *store.MessageRecipients, native nativeRead) core.Value {
	values := make([]core.Value, len(recipients.List))
	for i, entry := range recipients.List {
		values[i] = objectOf(
			fld("role", core.StringValue(entry.Role)),
			fld("nom", nullableTextValue(entry.Name)),       //nolint:misspell // internal key, translated at the boundary
			fld("mail", nullableTextValue(entry.Mail)),      //nolint:misspell // internal key, translated at the boundary
			fld("titulaire", core.BoolValue(entry.IsOwner)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	var note = core.NullValue()
	if !recipients.OwnerListed {
		note = core.StringValue(native.rt.tr.T("msg.services_etat.owner_not_in_recipients")) //nolint:misspell // internal message key
	}
	return objectOf(
		fld("liste", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("note", note),
	)
}

// recentConversationValue is the recent conversation around a message (`discussion_recente`).
func recentConversationValue(items []store.RecentMessageLine, native nativeRead) core.Value {
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = objectOf(
			fld("id", core.IntValue(item.ID)),
			fld("auteur", core.StringValue(afficheAuthor(item, native))), //nolint:misspell // internal key, translated at the boundary
			fld("emetteur", nullableTextValue(item.Sender)),              //nolint:misspell // internal key, translated at the boundary
			fld("recu_paris", nullableTextValue(item.ReceivedLocal)),     //nolint:misspell // internal key, translated at the boundary
			fld("apercu", core.StringValue(item.Preview)),                //nolint:misspell // internal key, translated at the boundary
			fld("statut", core.StringValue(item.Status)),                 //nolint:misspell // internal key, translated at the boundary
		)
	}
	return core.ListValue(values)
}

// afficheAuthor is `auteur_affiche` for one recent message.
func afficheAuthor(item store.RecentMessageLine, native nativeRead) string {
	if item.Sender != nil && (*item.Sender == "assistant" || *item.Sender == "assistant_presume") { //nolint:misspell // stored sender values, shared with Python
		return "[agent]"
	}
	if item.Sender != nil && *item.Sender == "titulaire" { //nolint:misspell // stored sender value, shared with Python
		return native.rt.tr.T("msg.emetteur.owner_label") //nolint:misspell // internal message key
	}
	if item.Author == nil {
		return ""
	}
	return *item.Author
}

// contextMessageValue is the answer of `context message` (`contexte_message`), empty blocks omitted.
func contextMessageValue(result store.ContextMessageResult, native nativeRead) core.Value {
	obj := core.NewOrderedObject()
	message := messageSummaryObject(result.Message.MessageSummaryLine, false)
	if result.Message.SourceRead != nil {
		message.Set("source_read", core.BoolValue(*result.Message.SourceRead))
	}
	message.Set("corps_texte", core.StringValue(result.Message.BodyText)) //nolint:misspell // internal key, translated at the boundary
	if result.Message.QuotedCut != nil {
		message.Set("cite", core.StringValue(native.rt.tr.T("msg.services_etat.quoted", //nolint:misspell // internal key and message key
			core.IntParam("n", int64(result.Message.QuotedCut.WordsRemoved)), core.IntParam("source", result.Message.QuotedCut.SourceID),
			core.IntParam("id", result.Message.ID))))
	}
	if result.Message.FollowRule != nil {
		message.Set("regle_suivi", followLineValue(*result.Message.FollowRule)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.Message.AttachmentsNotListed {
		message.Set("pieces_non_listees", core.StringValue(native.rt.tr.T("msg.services_memoire.attachments_not_listed", //nolint:misspell // internal key and message key
			core.IntParam("id", result.Message.ID))))
	}
	obj.Set("message", core.ObjectValue(message))
	if len(result.RecentConversation) > 0 {
		obj.Set("discussion_recente", recentConversationValue(result.RecentConversation, native)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.Person != nil {
		obj.Set("personne", personProfileValueHist(*result.Person, false)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.Case != nil {
		obj.Set("dossier", caseProfileValue(*result.Case)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.Topic != nil {
		obj.Set("sujet", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("slug", core.StringValue(result.Topic.Slug)),
			fld("libelle", core.StringValue(result.Topic.Caption)), //nolint:misspell // internal key, translated at the boundary
			fld("perimetre", core.StringValue(result.Topic.Scope)), //nolint:misspell // internal key, translated at the boundary
		))
	}
	if len(result.ApplicableMandates) > 0 {
		obj.Set("mandats_applicables", applicableMandatesValue(result.ApplicableMandates)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("historique_reponses", replyHistoryValue(result.ReplyHistory)) //nolint:misspell // internal key, translated at the boundary
	if len(result.RecentLog) > 0 {
		obj.Set("journal_recent", recentLogValue(result.RecentLog)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("suite", core.StringValue(native.rt.tr.T("msg.services_etat.rules_in_brief", //nolint:misspell // internal key and message key
		core.IntParam("id", result.Message.ID))))
	return core.ObjectValue(obj)
}

// contextPersonValue is the answer of `context person` (`contexte_personne`).
func contextPersonValue(result store.ContextPersonResult, native nativeRead) core.Value {
	recent := make([]core.Value, len(result.RecentMessages))
	for i, line := range result.RecentMessages {
		recent[i] = messageSummaryValue(line)
	}
	cases := make([]core.Value, len(result.OpenCases))
	for i, line := range result.OpenCases {
		cases[i] = caseSummaryValue(line)
	}
	obj := core.NewOrderedObject(
		fld("personne", personProfileValue(result.Person)),                             //nolint:misspell // internal key, translated at the boundary
		fld("messages_recents", core.ListValue(recent)),                                //nolint:misspell // internal key, translated at the boundary
		fld("dossiers_ouverts", core.ListValue(cases)),                                 //nolint:misspell // internal key, translated at the boundary
		fld("regles", ruleLinesValue(result.Rules)),                                    //nolint:misspell // internal key, translated at the boundary
		fld("mandats_applicables", applicableMandatesValue(result.ApplicableMandates)), //nolint:misspell // internal key, translated at the boundary
	)
	obj.Set("historique_reponses", replyHistoryValue(result.ReplyHistory)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("journal_recent", recentLogValue(result.RecentLog))            //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// contextCaseValue is the answer of `context case` (`contexte_dossier`).
func contextCaseValue(result store.ContextCaseResult, native nativeRead) core.Value {
	people := make([]core.Value, len(result.People))
	for i, profile := range result.People {
		people[i] = personProfileValueHist(profile, false)
	}
	recent := make([]core.Value, len(result.RecentMessages))
	for i, line := range result.RecentMessages {
		recent[i] = messageSummaryValue(line)
	}
	obj := core.NewOrderedObject(
		fld("dossier", caseProfileValue(result.Case)),                                  //nolint:misspell // internal key, translated at the boundary
		fld("personnes", core.ListValue(people)),                                       //nolint:misspell // internal key, translated at the boundary
		fld("messages_recents", core.ListValue(recent)),                                //nolint:misspell // internal key, translated at the boundary
		fld("regles", ruleLinesValue(result.Rules)),                                    //nolint:misspell // internal key, translated at the boundary
		fld("mandats_applicables", applicableMandatesValue(result.ApplicableMandates)), //nolint:misspell // internal key, translated at the boundary
	)
	obj.Set("historique_reponses", replyHistoryValue(result.ReplyHistory)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("journal_recent", recentLogValue(result.RecentLog))            //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// ruleLinesValue is a list of context rules.
func ruleLinesValue(lines []store.RuleLine) core.Value {
	values := make([]core.Value, len(lines))
	for i, line := range lines {
		values[i] = ruleLineValue(line)
	}
	return core.ListValue(values)
}

// applicableMandatesValue is the matrix rules aiming at a context (Python applicable-mandates helper).
func applicableMandatesValue(lines []store.ApplicableMandateLine) core.Value {
	values := make([]core.Value, len(lines))
	for i, line := range lines {
		values[i] = objectOf(
			fld("regle", core.IntValue(line.RuleID)),                  //nolint:misspell // internal key, translated at the boundary
			fld("envoi", core.StringValue(line.Send)),                 //nolint:misspell // internal key, translated at the boundary
			fld("marque", core.StringValue(line.Mark)),                //nolint:misspell // internal key, translated at the boundary
			fld("mandat", int64PtrValue(line.MandateID)),              //nolint:misspell // internal key, translated at the boundary
			fld("titre", nullableTextValue(line.MandateTitle)),        //nolint:misspell // internal key, translated at the boundary
			fld("defaut_systeme", core.BoolValue(line.SystemDefault)), //nolint:misspell // internal key, translated at the boundary
			fld("parole", nullableTextValue(line.Approval)),           //nolint:misspell // internal key, translated at the boundary
		)
	}
	return core.ListValue(values)
}

// replyHistoryValue is the past proposals and sends of a context (`_historique_envois`).
func replyHistoryValue(history store.SendHistory) core.Value {
	proposals := make([]core.Value, len(history.Proposals))
	for i, entry := range history.Proposals {
		proposals[i] = objectOf(
			fld("id", core.IntValue(entry.ID)),
			fld("le", nullableTextValue(entry.At)),                      //nolint:misspell // internal key, translated at the boundary
			fld("message", ptrIntValue(entry.MessageID)),                //nolint:misspell // internal key, shared with Python
			fld("texte", core.StringValue(entry.TextPreview)),           //nolint:misspell // internal key, translated at the boundary
			fld("jugement_auto", nullableTextValue(entry.AutoJudgment)), //nolint:misspell // internal key, translated at the boundary
			fld("action", core.StringValue(entry.Action)),
			fld("etat", core.StringValue(entry.State)),                       //nolint:misspell // internal key, translated at the boundary
			fld("reponse_titulaire", nullableTextValue(entry.OwnerResponse)), //nolint:misspell // internal key, translated at the boundary
			fld("verdict", nullableTextValue(entry.Verdict)),                 //nolint:misspell // internal key, translated at the boundary
		)
	}
	sends := make([]core.Value, len(history.Sends))
	for i, entry := range history.Sends {
		sends[i] = objectOf(
			fld("id", core.IntValue(entry.ID)),
			fld("le", nullableTextValue(entry.At)), //nolint:misspell // internal key, translated at the boundary
			fld("mode", nullableTextValue(entry.Mode)),
			fld("marque", nullableTextValue(entry.Mark)),   //nolint:misspell // internal key, translated at the boundary
			fld("simule", core.BoolValue(entry.Simulated)), //nolint:misspell // internal key, translated at the boundary
			fld("message", ptrIntValue(entry.MessageID)),   //nolint:misspell // internal key, shared with Python
			fld("type", nullableTextValue(entry.Type)),
		)
	}
	return objectOf(
		fld("propositions", core.ListValue(proposals)), //nolint:misspell // internal key, shared with Python
		fld("envois", core.ListValue(sends)),           //nolint:misspell // internal key, translated at the boundary
	)
}

// recentLogValue is the recent log entries of a context (`journal_lister`).
func recentLogValue(lines []store.ContextLogLine) core.Value {
	values := make([]core.Value, len(lines))
	for i, entry := range lines {
		obj := core.NewOrderedObject(
			fld("id", core.IntValue(entry.ID)),
			fld("le", nullableTextValue(entry.At)), //nolint:misspell // internal key, translated at the boundary
			fld("type", core.StringValue(entry.Type)),
			fld("titre", core.StringValue(entry.Title)), //nolint:misspell // internal key, translated at the boundary
			fld("texte", core.StringValue(entry.Text)),  //nolint:misspell // internal key, translated at the boundary
			fld("ticket", nullableTextValue(entry.Ticket)),
		)
		if entry.PersonID != nil {
			obj.Set("personne_id", core.IntValue(*entry.PersonID)) //nolint:misspell // internal key, translated at the boundary
		}
		if entry.CaseID != nil {
			obj.Set("dossier_id", core.IntValue(*entry.CaseID)) //nolint:misspell // internal key, translated at the boundary
		}
		values[i] = core.ObjectValue(obj)
	}
	return core.ListValue(values)
}

// channelLineValue is one known conversation (`canal_lister`): a conversation never messaged
// keeps its null `dernier`, as the reference answers it.
func channelLineValue(line store.ChannelLine) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(line.ID)),
		fld("systeme", core.StringValue(line.System)), //nolint:misspell // internal key, translated at the boundary
		fld("type", core.StringValue(line.Type)),
		fld("titre", nullableTextValue(line.Title)),            //nolint:misspell // internal key, translated at the boundary
		fld("ref_externe", core.StringValue(line.ExternalRef)), //nolint:misspell // internal key, translated at the boundary
		fld("messages", core.IntValue(line.Messages)),
	)
	if line.LastLocal == nil {
		obj.Set("dernier", core.NullValue()) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("dernier_paris", nullableTextValue(line.LastLocal)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("chaud", core.BoolValue(line.Hot))                  //nolint:misspell // internal key, translated at the boundary
	obj.Set("reactif", core.BoolValue(line.Reactive))           //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// reactiveChannelValue is one conversation in reactive mode (`canal_reactifs`).
func reactiveChannelValue(line store.ReactiveChannelLine) core.Value {
	return objectOf(
		fld("canal", core.IntValue(line.Channel)),   //nolint:misspell // internal key, translated at the boundary
		fld("titre", nullableTextValue(line.Title)), //nolint:misspell // internal key, translated at the boundary
		fld("type", core.StringValue(line.Type)),
		fld("ref_externe", core.StringValue(line.ExternalRef)),           //nolint:misspell // internal key, translated at the boundary
		fld("reactif_jusqu_a", nullableTextValue(line.ReactiveUntil)),    //nolint:misspell // internal key, translated at the boundary
		fld("reste_min", core.IntValue(int64(line.RemainingMin))),        //nolint:misspell // internal key, translated at the boundary
		fld("reportes_en_attente", core.IntValue(line.PostponedPending)), //nolint:misspell // internal key, translated at the boundary
	)
}

// exchangesValue is the answer of `exchanges` (`echanges`), coverage block included.
func exchangesValue(result store.ExchangesResult, native nativeRead, coverage *store.CollectionCoverageBlock) core.Value {
	entries := make([]core.Value, len(result.Exchanges))
	for i, entry := range result.Exchanges {
		entries[i] = exchangeEntryValue(entry)
	}
	obj := core.NewOrderedObject(
		exchangesSubject(result),
		fld("periode", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("depuis_paris", nullableTextValue(result.Period.SinceLocal)), //nolint:misspell // internal key, translated at the boundary
			fld("n", core.IntValue(int64(result.Period.N))),
			fld("canal", nullableTextValue(result.Period.Channel)), //nolint:misspell // internal key, translated at the boundary
		)),
		fld("total_trouve", core.IntValue(int64(result.TotalFound))),                         //nolint:misspell // internal key, translated at the boundary
		fld("retourne", core.IntValue(int64(result.Returned))),                               //nolint:misspell // internal key, translated at the boundary
		fld("ordre", core.StringValue(native.rt.tr.T("msg.services_echanges.order_chrono"))), //nolint:misspell // internal key and message key
		fld("echanges", core.ListValue(entries)),                                             //nolint:misspell // internal key, translated at the boundary
	)
	if result.PartialReading != nil {
		obj.Set("lecture_partielle", core.StringValue(partialReadingSentence(result.PartialReading, result.Person.Name, result.Person.Slug, native)))
	}
	if result.TotalFound > result.Returned {
		obj.Set("coupe", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
	}
	if coverage != nil {
		obj.Set("couverture", coverageValue(coverage)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// exchangesSubject is who or what the exchanges are read from: the person, or the conversation.
func exchangesSubject(result store.ExchangesResult) core.Field {
	if c := result.Conversation; c != nil {
		return fld("conversation", objectOf(
			fld("id", core.IntValue(c.ID)),
			fld("titre", nullableTextValue(c.Title)), //nolint:misspell // internal key, translated at the boundary
			fld("canal_type", core.StringValue(c.Type)),
		))
	}
	return fld("personne", objectOf( //nolint:misspell // internal key, translated at the boundary
		fld("id", core.IntValue(result.Person.ID)),
		fld("slug", core.StringValue(result.Person.Slug)),
		fld("nom", core.StringValue(result.Person.Name)), //nolint:misspell // internal key, translated at the boundary
		fld("nature", shownNatureValue(result.Person.Nature)),
	))
}

// exchangeEntryValue is one exchange (`presenter`).
func exchangeEntryValue(entry core.ExchangeEntry) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(entry.ID)),
		fld("quand_paris", core.StringValue(entry.WhenLocal)),  //nolint:misspell // internal key, translated at the boundary
		fld("canal", core.StringValue(entry.Channel)),          //nolint:misspell // internal key, translated at the boundary
		fld("canal_type", core.StringValue(entry.ChannelType)), //nolint:misspell // internal key, translated at the boundary
		fld("sens", core.StringValue(entry.Direction)),         //nolint:misspell // internal key, translated at the boundary
		fld("emetteur", nullableTextValue(entry.Sender)),       //nolint:misspell // internal key, translated at the boundary
		fld("texte", core.StringValue(entry.Text)),             //nolint:misspell // internal key, translated at the boundary
		fld("tronque", core.BoolValue(entry.Truncated)),        //nolint:misspell // internal key, translated at the boundary
	)
	if entry.EchoOf != nil {
		obj.Set("echo_de", core.IntValue(*entry.EchoOf)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// partialReadingSentence is `indice`: a newer exchange stands outside the filtered reading.
func partialReadingSentence(partial *store.PartialReadingLine, name, slug string, native nativeRead) string {
	ref := slug
	if ref == "" {
		ref = strconv.FormatInt(partial.MessageID, 10)
	}
	when := ""
	if partial.WhenLocal != nil {
		when = *partial.WhenLocal
	}
	return native.rt.tr.T("msg.services_echos.partial_reading", //nolint:misspell // internal message key
		core.StringParam("nom", name), core.StringParam("canal", choiceEnglish(partial.ChannelType)),
		core.StringParam("quand", when), core.StringParam("ref", ref)) //nolint:misspell // internal param names
}

// coverageValue is the `couverture` block of a filtered reading.
func coverageValue(block *store.CollectionCoverageBlock) core.Value {
	accounts := make([]core.Value, len(block.Accounts))
	for i, account := range block.Accounts {
		accounts[i] = objectOf(
			fld("compte", core.StringValue(account.Account)),                    //nolint:misspell // internal key, translated at the boundary
			fld("provider", core.StringValue(account.Provider)),                 //nolint:misspell // internal key, shared with Python
			fld("couvert_depuis", nullableTextValue(account.CoveredSinceLocal)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	return objectOf(
		fld("comptes", core.ListValue(accounts)),              //nolint:misspell // internal key, translated at the boundary
		fld("avertissement", core.StringValue(block.Warning)), //nolint:misspell // internal key, translated at the boundary
	)
}

// shownNatureValue is the nature of a person, null when the key is not shown it, as on their card.
func shownNatureValue(nature string) core.Value {
	if nature == "" {
		return core.NullValue()
	}
	return core.StringValue(nature)
}
