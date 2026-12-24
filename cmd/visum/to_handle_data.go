// The JSON data objects of the native `visum to-handle` views (from `vue_conversations`,
// `vue_a_traiter` and their side blocks in `services_etat.py`): internal keys in the
// reference order, translated at the output boundary like every native command.
package main

import (
	"fmt"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// toHandleData builds the internal data object of the conversations view.
func toHandleData(result store.ToHandleResult, native nativeRead) core.Value {
	obj := core.NewOrderedObject()
	obj.Set("total", core.IntValue(int64(result.Total)))
	obj.Set("conversations", sectionCountsValue(result.Counts))
	obj.Set("etats", stateCountsValue(result.States))
	obj.Set("dossiers_en_attente", core.IntValue(int64(result.CasesWaiting))) //nolint:misspell // internal key, translated at the boundary
	if result.Hidden != nil {
		obj.Set("caches", core.StringValue(*result.Hidden)) //nolint:misspell // internal key, translated at the boundary
	}
	sectionNames := core.ConversationSections
	if resultHasAllSections(result) {
		sectionNames = core.ConversationAllSections
	}
	for _, name := range sectionNames {
		list := result.Sections[name]
		values := make([]core.Value, len(list))
		for i, entry := range list {
			values[i] = conversationValue(entry, native)
		}
		obj.Set(sectionInternalKey(name), core.ListValue(values))
	}
	cases := make([]core.Value, len(result.Cases))
	for i, entry := range result.Cases {
		cases[i] = caseSectionValue(entry, native)
	}
	obj.Set("dossiers", core.ListValue(cases)) //nolint:misspell // internal key, translated at the boundary
	appendToHandleBlocks(&obj, result.Suites, result.Deferred, result.Onboarding, result.ClosedNoReply, native)
	if result.Checkpoint != nil {
		appendCheckpointBlocks(&obj, result.Checkpoint, native)
	}
	return core.ObjectValue(obj)
}

// resultHasAllSections reports whether the hidden sections were read.
func resultHasAllSections(result store.ToHandleResult) bool {
	_, ok := result.Sections[core.ConversationSectionInformational]
	return ok
}

// sectionInternalKey is the stored section name of an English section key.
func sectionInternalKey(section string) string {
	switch section {
	case core.ConversationSectionToHandle:
		return "a_traiter" //nolint:misspell // internal key, translated at the boundary
	case core.ConversationSectionInformational:
		return "informatifs" //nolint:misspell // internal key, translated at the boundary
	case core.ConversationSectionHandled:
		return "traites" //nolint:misspell // internal key, translated at the boundary
	default:
		return section
	}
}

// sectionCountsValue is the conversations count object, in section order.
func sectionCountsValue(counts map[string]int) core.Value {
	obj := core.NewOrderedObject()
	for _, name := range core.ConversationAllSections {
		obj.Set(sectionInternalKey(name), core.IntValue(int64(counts[name])))
	}
	return core.ObjectValue(obj)
}

// stateCountsValue is the states count object, in canonical order.
func stateCountsValue(counts map[string]int) core.Value {
	obj := core.NewOrderedObject()
	for _, state := range core.TriageStates {
		obj.Set(state, core.IntValue(int64(counts[state])))
	}
	return core.ObjectValue(obj)
}

// conversationValue is one grouped conversation (`_conversation_publique` plus its flags).
func conversationValue(entry store.ToHandleConversation, native nativeRead) core.Value {
	obj := core.NewOrderedObject(
		core.Field{Key: "conversation", Value: ptrIntValue(entry.Conversation)},
		core.Field{Key: "titre", Value: nullableTextValue(entry.Title)},           //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "canal_type", Value: core.StringValue(entry.ChannelType)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "etat", Value: core.StringValue(entry.State)},             //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "cause", Value: core.StringValue(entry.Cause)},
		core.Field{Key: "messages", Value: core.IntValue(int64(entry.Messages))},
		core.Field{Key: "ids", Value: int64ListValue(entry.IDs)},
		core.Field{Key: "derniere_reception_paris", Value: nullableTextValue(entry.LastReceived)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "urgence", Value: core.StringValue(entry.Urgency)},                        //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "premier_contact", Value: core.BoolValue(entry.FirstContact)},             //nolint:misspell // internal key, translated at the boundary
	)
	if len(entry.ToValidate) > 0 {
		obj.Set("a_valider", int64ListValue(entry.ToValidate)) //nolint:misspell // internal key, translated at the boundary
	}
	if entry.CoveredBy != nil {
		conversation := int64(0)
		if entry.Conversation != nil {
			conversation = *entry.Conversation
		}
		prog := native.rt.tr.Prog
		obj.Set("couvert_par", core.IntValue(*entry.CoveredBy))                                                                    //nolint:misspell // internal key, translated at the boundary
		obj.Set("voir", core.StringValue(fmt.Sprintf("%s message show %d", prog, *entry.CoveredBy)))                               //nolint:misspell // internal key, translated at the boundary
		obj.Set("commande", core.StringValue(fmt.Sprintf("%s message confirm %d --outcome settled|to_reply", prog, conversation))) //nolint:misspell // internal key, translated at the boundary
	}
	if len(entry.ToConfirm) > 0 {
		obj.Set("a_confirmer", int64ListValue(entry.ToConfirm)) //nolint:misspell // internal key, translated at the boundary
	}
	if entry.SourceUnread != nil {
		obj.Set("source_unread", core.BoolValue(*entry.SourceUnread))
	}
	if len(entry.TakenBy) > 0 {
		obj.Set("taken_by", strListValue(entry.TakenBy))
	}
	if len(entry.Notes) > 0 {
		obj.Set("a_noter", strListValue(entry.Notes)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// caseSectionValue is one case of the cases section (`_dossier_public` with its reasons).
func caseSectionValue(entry core.CaseSectionEntry, native nativeRead) core.Value {
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "dossier", Value: core.IntValue(entry.CaseID)},                          //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "titre", Value: core.StringValue(entry.Title)},                          //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "dossier_etat", Value: core.StringValue(entry.CaseState)},               //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "echeance_paris", Value: localTextValue(entry.Deadline, native.rt.loc)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "jours_ouvres", Value: intPtrValue(entry.WorkingDays)},                  //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "raisons", Value: strListValue(entry.Reasons)},                          //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "nouveaux", Value: core.IntValue(int64(entry.NewMessages))},             //nolint:misspell // internal key, translated at the boundary
	))
}

// appendToHandleBlocks appends the suites, deferred qualifications, onboarding and
// closed-without-reply blocks shared by both views, in the reference order.
func appendToHandleBlocks(obj *core.OrderedObject, suites []store.SuiteEntry, deferred *store.DeferredQualification,
	block *core.OnboardingBlock, closed []store.NoReplyEntry, native nativeRead) {
	if len(suites) > 0 {
		values := make([]core.Value, len(suites))
		for i, suite := range suites {
			values[i] = suiteValue(suite)
		}
		obj.Set("suites", core.ListValue(values))
	}
	if deferred != nil {
		obj.Set("qualification_differee", deferredValue(*deferred)) //nolint:misspell // internal key, translated at the boundary
	}
	if block != nil {
		obj.Set("mise_en_service", onboardingValue(*block, native)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(closed) > 0 {
		values := make([]core.Value, len(closed))
		for i, entry := range closed {
			values[i] = noReplyValue(entry)
		}
		obj.Set("clos_sans_reponse", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
}

// suiteValue is one follow-up line.
func suiteValue(suite store.SuiteEntry) core.Value {
	obj := core.NewOrderedObject(
		core.Field{Key: "message_id", Value: core.IntValue(suite.MessageID)},
		core.Field{Key: "titre", Value: nullableTextValue(suite.Title)},   //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "auteur", Value: nullableTextValue(suite.Author)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "a_faire", Value: nullableTextValue(suite.ToDo)},  //nolint:misspell // internal key, translated at the boundary
	)
	if suite.Ticket != nil {
		obj.Set("ticket", core.StringValue(*suite.Ticket))
	}
	obj.Set("relance_paris", core.StringValue(suite.RetryLocal)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("suite", core.StringValue(suite.Next))
	return core.ObjectValue(obj)
}

// noReplyValue is one closed-without-reply line.
func noReplyValue(entry store.NoReplyEntry) core.Value {
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "message_id", Value: core.IntValue(entry.MessageID)},
		core.Field{Key: "conversation", Value: core.IntValue(entry.Conversation)},
		core.Field{Key: "titre", Value: nullableTextValue(entry.Title)},             //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "auteur", Value: nullableTextValue(entry.Author)},           //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "recu_paris", Value: core.StringValue(entry.ReceivedLocal)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "ticket", Value: nullableTextValue(entry.Ticket)},
		core.Field{Key: "suite", Value: core.StringValue(entry.Next)},
	))
}

// deferredValue is the deferred-qualification block.
func deferredValue(deferred store.DeferredQualification) core.Value {
	obj := core.NewOrderedObject()
	if len(deferred.Contacts) > 0 {
		contacts := make([]core.Value, len(deferred.Contacts))
		for i, contact := range deferred.Contacts {
			entry := core.NewOrderedObject(
				core.Field{Key: "nom", Value: core.StringValue(contact.Name)},               //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "identifiant", Value: core.StringValue(contact.Identifier)}, //nolint:misspell // internal key, translated at the boundary
			)
			if contact.PersonID != nil {
				entry.Set("personne_id", core.IntValue(*contact.PersonID)) //nolint:misspell // internal key, translated at the boundary
			}
			entry.Set("occurrences", core.IntValue(int64(contact.Occurrences)))
			entry.Set("repeated", core.BoolValue(contact.Repeated))
			contacts[i] = core.ObjectValue(entry)
		}
		obj.Set("contacts", core.ListValue(contacts))
	}
	if len(deferred.Subjects) > 0 {
		subjects := make([]core.Value, len(deferred.Subjects))
		for i, subject := range deferred.Subjects {
			subjects[i] = core.ObjectValue(core.NewOrderedObject(
				core.Field{Key: "nom", Value: core.StringValue(subject.Name)},               //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "identifiant", Value: core.StringValue(subject.Identifier)}, //nolint:misspell // internal key, translated at the boundary
			))
		}
		obj.Set("sujets", core.ListValue(subjects)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("commandes_suivantes", strListValue(deferred.NextCommands)) //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// onboardingValue is the onboarding block (`mise_en_service`).
func onboardingValue(block core.OnboardingBlock, native nativeRead) core.Value {
	sources := make([]core.Value, len(block.Sources))
	for i, source := range block.Sources {
		commissioned := core.NullValue()
		if source.CommissionedAt != "" {
			commissioned = core.StringValue(source.CommissionedAt)
		}
		sources[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "compte", Value: core.StringValue(source.Account)},       //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "connecteur", Value: core.StringValue(source.Connector)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "mis_en_service_le", Value: commissioned},                //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "passes", Value: core.IntValue(int64(source.Passes))},
			core.Field{Key: "messages", Value: core.IntValue(int64(source.Messages))},
			core.Field{Key: "historique_initial", Value: core.IntValue(int64(source.InitialHistory))},     //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "personnes", Value: core.IntValue(int64(source.People))},                      //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "personnes_a_qualifier", Value: core.IntValue(int64(source.PeopleToQualify))}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "groupes_a_decider", Value: core.IntValue(int64(source.GroupsToDecide))},      //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "age_jours", Value: core.IntValue(int64(source.AgeDays))},                     //nolint:misspell // internal key, translated at the boundary
		))
	}
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "etat", Value: core.StringValue(block.State)},  //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "vierge", Value: core.BoolValue(block.Virgin)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "sources", Value: core.ListValue(sources)},
		core.Field{Key: "lignes", Value: strListValue(block.Lines)}, //nolint:misspell // internal key, translated at the boundary
	))
}

// toHandleMessagesData builds the internal data object of the per-message view.
func toHandleMessagesData(result store.ToHandleMessagesResult, native nativeRead) core.Value {
	obj := core.NewOrderedObject()
	obj.Set("total", core.IntValue(int64(result.Total)))
	obj.Set("etats", stateCountsValue(result.States))
	obj.Set("messages", summariesWithStateValue(result.Messages))
	obj.Set("a_confirmer", summariesWithStateValue(result.Confirm)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("a_lire", summariesWithStateValue(result.ToRead))       //nolint:misspell // internal key, translated at the boundary
	if result.Hidden != nil {
		obj.Set("caches", core.StringValue(*result.Hidden)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.HasAll {
		obj.Set("informatifs", summariesWithStateValue(result.Informational)) //nolint:misspell // internal key, translated at the boundary
		obj.Set("traites", summariesWithStateValue(result.Handled))           //nolint:misspell // internal key, translated at the boundary
	}
	appendToHandleBlocks(&obj, result.Suites, result.Deferred, result.Onboarding, result.ClosedNoReply, native)
	if result.Checkpoint != nil {
		appendCheckpointBlocks(&obj, result.Checkpoint, native)
	}
	return core.ObjectValue(obj)
}

func summariesWithStateValue(items []store.TriageSummaryWithState) core.Value {
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = summaryWithStateValue(item)
	}
	return core.ListValue(values)
}

// summaryWithStateValue is one summary with its state fields appended.
func summaryWithStateValue(item store.TriageSummaryWithState) core.Value {
	obj := summaryValue(item.Summary).Object
	obj.Set("etat", core.StringValue(item.State)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("cause", core.StringValue(item.Cause))
	obj.Set("couvert_par", ptrIntValue(item.CoveredBy)) //nolint:misspell // internal key, translated at the boundary
	return core.ObjectValue(obj)
}

// summaryValue is one short message line (`resume_message` plus rule and source flag).
func summaryValue(summary store.TriageSummary) core.Value {
	obj := core.NewOrderedObject(
		core.Field{Key: "id", Value: core.IntValue(summary.ID)},
		core.Field{Key: "canal", Value: nullableTextValue(summary.Channel)},            //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "canal_type", Value: nullableTextValue(summary.ChannelType)},   //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "auteur", Value: nullableTextValue(summary.Author)},            //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "de_titulaire", Value: core.BoolValue(summary.FromOwner)},      //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "emetteur", Value: nullableTextValue(summary.Sender)},          //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "etiquette", Value: nullableTextValue(summary.Label)},          //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "recu_paris", Value: nullableTextValue(summary.ReceivedLocal)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "objet", Value: nullableTextValue(summary.Subject)},            //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "apercu", Value: core.StringValue(summary.Preview)},            //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "statut", Value: core.StringValue(summary.Status)},             //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "urgence", Value: nullableTextValue(summary.Urgency)},          //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "pieces", Value: core.BoolValue(summary.HasAttachments)},       //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "sujet_id", Value: ptrIntValue(summary.TopicID)},               //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "dossier_id", Value: ptrIntValue(summary.CaseID)},              //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "relance_paris", Value: nullableTextValue(summary.RetryLocal)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "mode", Value: summaryModeValue(summary.Mode)},
	)
	if summary.FollowRule != nil {
		obj.Set("regle_suivi", followLineValue(*summary.FollowRule)) //nolint:misspell // internal key, translated at the boundary
	}
	if summary.SourceRead != nil {
		obj.Set("source_read", core.BoolValue(*summary.SourceRead))
	}
	return core.ObjectValue(obj)
}

// summaryModeValue is the `mode` resume of one summary.
func summaryModeValue(mode *store.TriageSummaryMode) core.Value {
	if mode == nil {
		return core.NullValue()
	}
	obj := core.NewOrderedObject(
		core.Field{Key: "envoi", Value: core.StringValue(mode.Send)},       //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "marque", Value: core.StringValue(mode.Mark)},      //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "mandat", Value: ptrIntValue(mode.MandateID)},      //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "regle_mode", Value: ptrIntValue(mode.ModeRuleID)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "parole", Value: nullableTextValue(mode.Approval)}, //nolint:misspell // internal key, translated at the boundary
	)
	if mode.QualifiedTopic != nil {
		hint := mode.QualifiedTopic
		qualified := make([]core.Value, len(hint.Qualified))
		for i, topic := range hint.Qualified {
			qualified[i] = core.ObjectValue(core.NewOrderedObject(
				core.Field{Key: "sujet_id", Value: core.IntValue(topic.TopicID)},   //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "envoi", Value: core.StringValue(topic.Send)},      //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "marque", Value: core.StringValue(topic.Mark)},     //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "mandat_id", Value: ptrIntValue(topic.MandateID)},  //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "regle_mode_id", Value: ptrIntValue(topic.RuleID)}, //nolint:misspell // internal key, translated at the boundary
			))
		}
		obj.Set("sujet_a_qualifier", core.ObjectValue(core.NewOrderedObject( //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "sujet_herite", Value: ptrIntValue(hint.InheritedTopic)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "si_qualifie", Value: core.ListValue(qualified)},         //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "lecture", Value: core.StringValue(hint.Reading)},        //nolint:misspell // internal key, translated at the boundary
		)))
	}
	return core.ObjectValue(obj)
}

// followLineValue is one follow rule as shown (`_affichage`).
func followLineValue(line store.FollowLine) core.Value {
	obj := core.NewOrderedObject(
		core.Field{Key: "id", Value: core.IntValue(line.ID)},
		core.Field{Key: "axe", Value: core.StringValue(line.Axis)},            //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "cible", Value: nullableTextValue(line.Target)},       //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "niveau", Value: core.StringValue(line.Level)},        //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "valide_du", Value: core.StringValue(line.ValidFrom)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "parole_id", Value: ptrIntValue(line.ApprovalID)},     //nolint:misspell // internal key, translated at the boundary
	)
	if line.ValidTo != nil {
		obj.Set("valide_au", core.StringValue(*line.ValidTo)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.UrgencyRuleID != nil {
		obj.Set("regle_urgence_id", core.IntValue(*line.UrgencyRuleID)) //nolint:misspell // internal key, translated at the boundary
	}
	if line.ToConfirm {
		obj.Set("a_confirmer", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// followListedValue is a line as the `follow` verbs answer it: with its priority and one-line text.
func followListedValue(line store.FollowLine, name core.FollowRefName, tr *core.Translator) core.Value {
	value := followLineValue(line)
	value.Object.Set("priority", ptrIntValue(line.Priority))
	if line.Key != nil {
		value.Object.Set("key", core.StringValue(*line.Key))
	}
	if len(line.Rule.When) > 0 {
		value.Object.Set("text", core.StringValue(core.FollowRuleText(line.Rule, name, tr)))
	}
	return value
}
