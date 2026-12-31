package main

import (
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func welcomeMandatesValue(items []store.WelcomeMandate) core.Value {
	mandates := make([]core.Value, len(items))
	for i, mandate := range items {
		mandates[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(mandate.ID)},
			core.Field{Key: "titre", Value: nullableTextValue(mandate.Title)},               //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "texte", Value: nullableTextValue(mandate.Text)},                //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "origine", Value: nullableTextValue(mandate.Origin)},            //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "supervision", Value: nullableTextValue(mandate.Supervision)},   //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "engagement", Value: core.StringValue(mandate.Commitment)},      //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "expire_paris", Value: nullableTextValue(mandate.ExpiresLocal)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "regles", Value: strListValue(mandate.Rules)},                   //nolint:misspell // internal key, translated at the boundary
		))
	}
	return core.ListValue(mandates)
}

func appendWelcomeWakeups(obj *core.OrderedObject, result store.WelcomeResult, tr *core.Translator) {
	wakeups := make([]core.Value, len(result.OpenWakeups))
	for i, wake := range result.OpenWakeups {
		wakeups[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(wake.ID)},
			core.Field{Key: "motif", Value: core.StringValue(wake.Cause)},               //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "le", Value: nullableTextValue(wake.AtLocal)},               //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "pris_en_compte", Value: core.BoolValue(wake.Acknowledged)}, //nolint:misspell // internal key, translated at the boundary
		))
	}
	obj.Set("reveils_ouverts", core.ListValue(wakeups)) //nolint:misspell // internal key, translated at the boundary
	if result.OldWakeups != nil {
		obj.Set("old_wakeups", core.StringValue(tr.AdviseText(tr.T("accueil.old_wakeups",
			core.IntParam("n", int64(result.OldWakeups.Count)),
			core.StringParam("since", result.OldWakeups.OldestLocal)))))
	}
	if len(result.FailedWakeups) > 0 {
		failed := make([]core.Value, len(result.FailedWakeups))
		for i, wake := range result.FailedWakeups {
			failed[i] = core.ObjectValue(core.NewOrderedObject(
				core.Field{Key: "id", Value: core.IntValue(wake.ID)},
				core.Field{Key: "motif", Value: core.StringValue(wake.Cause)}, //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "le", Value: nullableTextValue(wake.AtLocal)}, //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "voir", Value: core.StringValue(wake.Show)},   //nolint:misspell // internal key, translated at the boundary
			))
		}
		obj.Set("reveils_rates", core.ListValue(failed)) //nolint:misspell // internal key, translated at the boundary
	}
	if result.NoWakeChannel {
		obj.Set("reveil_aucun", core.StringValue(tr.AdviseText(tr.T("accueil.reveil_aucun")))) //nolint:misspell // internal key, translated at the boundary
	}
}

func welcomeUncertainValue(items []store.UncertainSend) core.Value {
	uncertain := make([]core.Value, len(items))
	for i, send := range items {
		uncertain[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "envoi", Value: core.IntValue(send.ID)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "type", Value: core.StringValue(send.Type)},
			core.Field{Key: "le", Value: nullableTextValue(send.AtLocal)},  //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "canal", Value: ptrIntValue(send.ChannelID)},   //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "message", Value: ptrIntValue(send.MessageID)}, //nolint:misspell // internal key, translated at the boundary
		))
	}
	return core.ListValue(uncertain)
}

func appendWelcomeDetails(obj *core.OrderedObject, result store.WelcomeResult, short bool, tr *core.Translator) {
	if short {
		obj.Set("regles", core.IntValue(int64(len(result.Rules))))             //nolint:misspell // internal key, translated at the boundary
		obj.Set("regles_a_trier", core.IntValue(int64(result.RulesToSort)))    //nolint:misspell // internal key, translated at the boundary
		obj.Set("regles_suivi", core.IntValue(int64(len(result.FollowRules)))) //nolint:misspell // internal key, translated at the boundary
		obj.Set("personnes_cles", core.IntValue(int64(result.KeyPeopleCount))) //nolint:misspell // internal key, translated at the boundary
		obj.Set("suite", core.StringValue(tr.T("accueil.suite")))              //nolint:misspell // internal key, translated at the boundary
		return
	}
	rules := make([]core.Value, len(result.Rules))
	for i, rule := range result.Rules {
		rules[i] = ruleLineValue(rule)
	}
	obj.Set("regles", core.ListValue(rules))                            //nolint:misspell // internal key, translated at the boundary
	obj.Set("regles_a_trier", core.IntValue(int64(result.RulesToSort))) //nolint:misspell // internal key, translated at the boundary
	people := make([]core.Value, len(result.KeyPeople))
	for i, person := range result.KeyPeople {
		people[i] = keyPersonValue(person)
	}
	obj.Set("personnes_cles", core.ListValue(people)) //nolint:misspell // internal key, translated at the boundary
	follows := make([]core.Value, len(result.FollowRules))
	for i, rule := range result.FollowRules {
		follows[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(rule.ID)},
			core.Field{Key: "axe", Value: core.StringValue(rule.Axis)},      //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "cible", Value: nullableTextValue(rule.Target)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "niveau", Value: core.StringValue(rule.Level)},  //nolint:misspell // internal key, translated at the boundary
		))
	}
	obj.Set("regles_suivi", core.ListValue(follows)) //nolint:misspell // internal key, translated at the boundary
}
