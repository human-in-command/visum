package main

import (
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func searchValue(answer store.SearchAnswer, startupSeconds, rankingSeconds float64,
	echoes map[int64]int64, partialReading string, coverage *store.CollectionCoverageBlock) core.Value {
	obj := core.NewOrderedObject(
		fld("requete_chars", core.IntValue(int64(answer.QueryChars))), //nolint:misspell // internal key, translated at the boundary
		fld("types", strListValue(answer.Types)),
		fld("resultats", searchItemsValue(answer.Results, echoes)), //nolint:misspell // internal key, translated at the boundary
	)
	if len(answer.Automated) > 0 {
		obj.Set("automatiques", searchItemsValue(answer.Automated, nil)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(answer.Records) > 0 {
		obj.Set("fiches", searchItemsValue(answer.Records, nil)) //nolint:misspell // internal key, translated at the boundary
	}
	people := make([]core.Value, len(answer.People))
	for i, person := range answer.People {
		bestScore := core.FloatValue(person.BestScore)
		if person.BestScore == 0 {
			bestScore = core.IntValue(0)
		}
		entry := core.NewOrderedObject(
			fld("personne_id", core.IntValue(person.PersonID)), //nolint:misspell // internal key, translated at the boundary
			fld("nom", nullableTextValue(person.Name)),         //nolint:misspell // internal key, translated at the boundary
			fld("messages", core.IntValue(int64(person.Messages))),
			fld("meilleur_score", bestScore), //nolint:misspell // internal key, translated at the boundary
		)
		if person.Card {
			entry.Set("fiche", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
		}
		people[i] = core.ObjectValue(entry)
	}
	obj.Set("personnes", core.ListValue(people)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("mesures", objectOf(                 //nolint:misspell // internal key, translated at the boundary
		fld("candidats_classes", core.IntValue(int64(answer.Measures.RankedCandidates))),          //nolint:misspell // internal key, translated at the boundary
		fld("demarrage_et_embedding_requete_s", core.FloatValue(startupSeconds)),                  //nolint:misspell // internal key, translated at the boundary
		fld("classement_s", core.FloatValue(rankingSeconds)),                                      //nolint:misspell // internal key, translated at the boundary
		fld("automates_declasses", core.IntValue(int64(answer.Measures.DemotedAutomatedSenders))), //nolint:misspell // internal key, translated at the boundary
	))
	obj.Set("indicatif", core.BoolValue(answer.Indicative)) //nolint:misspell // internal key, translated at the boundary
	semantic := "disponible"                                //nolint:misspell // internal semantic values, shared with Python
	if answer.Semantic != "available" {
		semantic = "indisponible" //nolint:misspell // internal semantic values, shared with Python
	}
	obj.Set("semantique", core.StringValue(semantic)) //nolint:misspell // internal key, translated at the boundary
	if answer.SemanticReason != nil {
		obj.Set("raison_semantique", core.StringValue(*answer.SemanticReason)) //nolint:misspell // internal key, translated at the boundary
	}
	if partialReading != "" {
		obj.Set("lecture_partielle", core.StringValue(partialReading)) //nolint:misspell // internal key, translated at the boundary
	}
	if coverage != nil {
		obj.Set("couverture", coverageValue(coverage)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

func searchItemsValue(items []store.SearchResultItem, echoes map[int64]int64) core.Value {
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = searchItemValue(item, echoes)
	}
	return core.ListValue(values)
}

func searchItemValue(item store.SearchResultItem, echoes map[int64]int64) core.Value {
	score := core.NullValue()
	if item.Score != nil {
		score = core.FloatValue(*item.Score)
	}
	obj := core.NewOrderedObject(
		fld("type", core.StringValue(item.Type)),
		fld("id", core.IntValue(item.ID)),
		fld("score", score),
		fld("lexical", core.BoolValue(item.Lexical)),
	)
	if item.Automated {
		obj.Set("automate", core.BoolValue(true)) //nolint:misspell // internal key, shared with Python
	}
	if item.Date != nil {
		obj.Set("date", core.StringValue(*item.Date))
	}
	if item.Person != nil {
		obj.Set("personne", core.StringValue(*item.Person)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.PersonID != nil {
		obj.Set("personne_id", core.IntValue(*item.PersonID)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Channel != nil {
		obj.Set("canal", core.StringValue(*item.Channel)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Sender != nil {
		obj.Set("emetteur", core.StringValue(*item.Sender)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Type == "message" {
		obj.Set("agent", core.BoolValue(item.Agent))
	}
	if item.State != nil {
		obj.Set("etat", core.StringValue(*item.State)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Answer != nil {
		obj.Set("reponse", core.StringValue(*item.Answer)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Attachment != nil {
		obj.Set("piece", core.StringValue(*item.Attachment)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.MessageID != nil {
		obj.Set("message_id", core.IntValue(*item.MessageID))
	}
	if item.Author != nil {
		obj.Set("auteur", core.StringValue(*item.Author)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Source != nil {
		obj.Set("source", core.StringValue(*item.Source))
	}
	if item.NoteAuthor != nil {
		obj.Set("note_auteur", core.StringValue(*item.NoteAuthor)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Excerpt != nil {
		obj.Set("extrait", core.StringValue(*item.Excerpt)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Link != nil {
		obj.Set("lien", core.StringValue(*item.Link)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Type == "message" && echoes != nil {
		if orig, ok := echoes[item.ID]; ok {
			obj.Set("echo_de", core.IntValue(orig)) //nolint:misspell // internal key, translated at the boundary
		}
	}
	return core.ObjectValue(obj)
}
