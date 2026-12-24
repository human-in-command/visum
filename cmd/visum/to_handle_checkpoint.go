// The checkpoint blocks of the native `visum to-handle --checkpoint` data object (from the
// checkpoint branch of `a_traiter` in `services_etat.py`): internal keys in the reference
// order, translated at the output boundary like every native command.
package main

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// appendCheckpointBlocks appends the checkpoint blocks in the reference order.
func appendCheckpointBlocks(obj *core.OrderedObject, extras *store.CheckpointExtras, native nativeRead) {
	obj.Set("point", core.StringValue(extras.Label))
	if len(extras.Paces) > 0 {
		values := make([]core.Value, len(extras.Paces))
		for i, pace := range extras.Paces {
			values[i] = paceValue(pace)
		}
		obj.Set("rythmes_reveil", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("depuis_le_point_precedent", sinceValue(extras.Since)) //nolint:misspell // internal key, translated at the boundary
	agenda := make([]core.Value, len(extras.TodayAgenda))
	for i, entry := range extras.TodayAgenda {
		agenda[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(entry.ID)},
			core.Field{Key: "debut_paris", Value: core.StringValue(entry.StartLocal)},  //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "fin_paris", Value: core.StringValue(entry.EndLocal)},      //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "sujet", Value: nullableTextValue(entry.Subject)},          //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "organisateur", Value: nullableTextValue(entry.Organizer)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "en_ligne", Value: core.BoolValue(entry.Online)},           //nolint:misspell // internal key, translated at the boundary
		))
	}
	obj.Set("agenda_du_jour", core.ListValue(agenda)) //nolint:misspell // internal key, translated at the boundary
	if extras.MorningPoint != nil {
		obj.Set("agenda_8h", agendaMorningValue(*extras.MorningPoint)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("synthese_lecture", readingValue(extras.Reading)) //nolint:misspell // internal key, translated at the boundary
	if extras.WeeklyReview != nil {
		obj.Set("apprentissage", weeklyReviewValue(*extras.WeeklyReview)) //nolint:misspell // internal key, translated at the boundary
	}
	dues := make([]core.Value, len(extras.DueRetries))
	for i, summary := range extras.DueRetries {
		dues[i] = summaryValue(summary)
	}
	obj.Set("relances_dues", core.ListValue(dues)) //nolint:misspell // internal key, translated at the boundary
	proposed := make([]core.Value, len(extras.ProposedMandates))
	for i, mandate := range extras.ProposedMandates {
		proposed[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(mandate.ID)},
			core.Field{Key: "titre", Value: nullableTextValue(mandate.Title)},                           //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "origine", Value: nullableTextValue(mandate.Origin)},                        //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "justification", Value: nullableTextValue(mandate.Justification)},           //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "propose_le", Value: localTextValue(&mandate.ProposedLocal, native.rt.loc)}, //nolint:misspell // internal key, translated at the boundary
		))
	}
	obj.Set("mandats_proposes", core.ListValue(proposed)) //nolint:misspell // internal key, translated at the boundary
	reports := make([]core.Value, len(extras.AutoReports))
	// a trial database stores its sends as real ones; nothing left, as `send` answered (#956)
	trial, err := trialDatabase(context.Background(), native)
	for i, report := range extras.AutoReports {
		report.Simulated = report.Simulated || (err == nil && trial)
		reports[i] = autoReportValue(report)
	}
	obj.Set("comptes_rendus_envois_auto", core.ListValue(reports))                                      //nolint:misspell // internal key, translated at the boundary
	obj.Set("lecture_pure", core.StringValue(native.rt.tr.M("msg.services_etat.read_only_checkpoint"))) //nolint:misspell // internal key, translated at the boundary
}

// paceValue is one wake pace as shown (`_affichage` of the pace service).
func paceValue(pace store.PaceLine) core.Value {
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "id", Value: core.IntValue(pace.ID)},
		core.Field{Key: "axe", Value: core.StringValue(pace.Axis)},                        //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "cible", Value: nullableTextValue(pace.Target)},                   //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "toutes_les_min", Value: core.IntValue(int64(pace.EveryMinutes))}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "raison", Value: core.StringValue(pace.Reason)},                   //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "fin_le", Value: nullableTextValue(pace.EndsAt)},                  //nolint:misspell // internal key, translated at the boundary
	))
}

// sinceValue is `depuis_le_point_precedent`.
func sinceValue(since store.SinceCheckpoint) core.Value {
	messages := make([]core.Value, len(since.Messages))
	for i, entry := range since.Messages {
		obj := summaryValue(entry.Summary).Object
		obj.Set("etat", core.StringValue(entry.State)) //nolint:misspell // internal key, translated at the boundary
		obj.Set("cause", core.StringValue(entry.Cause))
		obj.Set("couvert_par", ptrIntValue(entry.CoveredBy))           //nolint:misspell // internal key, translated at the boundary
		obj.Set("deja_signale", core.BoolValue(entry.AlreadySignaled)) //nolint:misspell // internal key, translated at the boundary
		if entry.Signaled != nil {
			obj.Set("signale_par_reveil", core.ObjectValue(core.NewOrderedObject( //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "reveil", Value: core.IntValue(entry.Signaled.ID)},                    //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "motif", Value: core.StringValue(entry.Signaled.Reason)},              //nolint:misspell // internal key, translated at the boundary
				core.Field{Key: "pris_en_compte", Value: core.BoolValue(entry.Signaled.Acknowledged)}, //nolint:misspell // internal key, translated at the boundary
			)))
		}
		messages[i] = core.ObjectValue(obj)
	}
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "depuis_paris", Value: core.StringValue(since.SinceLocal)},   //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "deja_signales", Value: core.IntValue(int64(since.Already))}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "jamais_signales", Value: core.IntValue(int64(since.Never))}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "messages", Value: core.ListValue(messages)},
	))
}

// readingValue is `synthese_lecture`.
func readingValue(block store.ReadingBlock) core.Value {
	obj := core.NewOrderedObject()
	groups := make([]core.Value, len(block.Groups))
	for i, group := range block.Groups {
		groups[i] = readingGroupValue(group)
	}
	obj.Set("groupes", core.ListValue(groups))               //nolint:misspell // internal key, translated at the boundary
	obj.Set("reste", core.ObjectValue(core.NewOrderedObject( //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "groupes", Value: core.IntValue(int64(block.RemainingGroups))}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "messages", Value: core.IntValue(int64(block.RemainingMessages))},
	)))
	obj.Set("ancien", core.ObjectValue(core.NewOrderedObject( //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "groupes", Value: core.IntValue(int64(block.OldGroupsCount))}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "messages", Value: core.IntValue(int64(block.OldMessages))},
	)))
	obj.Set("revue_hebdo_le", core.StringValue(block.WeeklyReviewDate)) //nolint:misspell // internal key, translated at the boundary
	if block.MoreLine != nil {
		obj.Set("ligne_reste", core.StringValue(*block.MoreLine)) //nolint:misspell // internal key, translated at the boundary
	}
	if block.OldLine != nil {
		obj.Set("ligne_ancien", core.StringValue(*block.OldLine)) //nolint:misspell // internal key, translated at the boundary
	}
	if block.Weekly != nil {
		groups := make([]core.Value, len(block.Weekly.Groups))
		for i, group := range block.Weekly.Groups {
			groups[i] = readingGroupValue(group)
		}
		obj.Set("revue_hebdo", core.ObjectValue(core.NewOrderedObject( //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "groupes", Value: core.ListValue(groups)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "messages", Value: core.IntValue(int64(block.Weekly.Messages))},
			core.Field{Key: "question", Value: core.StringValue(block.Weekly.Question)},
			core.Field{Key: "mute_a_proposer", Value: int64ListValue(block.Weekly.MuteToSuggest)}, //nolint:misspell // internal key, translated at the boundary
		)))
	}
	return core.ObjectValue(obj)
}

// readingGroupValue is `_groupe_public`.
func readingGroupValue(group store.ReadingGroupPublic) core.Value {
	var source core.Value
	if group.IsTeam {
		source = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "team", Value: core.StringValue(group.Team)},
		))
	} else {
		senders := group.Senders
		if senders == nil {
			senders = []string{}
		}
		source = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "senders", Value: strListValue(senders)},
		))
	}
	obj := core.NewOrderedObject(
		core.Field{Key: "conversation", Value: ptrIntValue(group.Conversation)},
		core.Field{Key: "titre", Value: nullableTextValue(group.Title)},           //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "canal_type", Value: core.StringValue(group.ChannelType)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "source", Value: source},
		core.Field{Key: "messages", Value: core.IntValue(int64(group.Messages))},
		core.Field{Key: "ids", Value: int64ListValue(group.IDs)},
		core.Field{Key: "montre", Value: core.IntValue(int64(group.Shown))}, //nolint:misspell // internal key, translated at the boundary
	)
	if group.Known {
		obj.Set("connu", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// weeklyReviewValue is the weekly learning review block.
func weeklyReviewValue(block store.WeeklyReviewBlock) core.Value {
	signals := make([]core.Value, len(block.Signals))
	for i, signal := range block.Signals {
		signals[i] = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "cle", Value: core.StringValue(signal.Key)},       //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "titre", Value: core.StringValue(signal.Title)},   //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "raison", Value: core.StringValue(signal.Reason)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "action", Value: core.StringValue(signal.Action)},
		))
	}
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "nb_signaux", Value: core.IntValue(int64(block.SignalCount))}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "signaux", Value: core.ListValue(signals)},                    //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "voir", Value: core.StringValue(block.See)},                   //nolint:misspell // internal key, translated at the boundary
	))
}

// autoReportValue is one unreported automatic send.
func autoReportValue(report store.AutoReportEntry) core.Value {
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "envoi", Value: core.IntValue(report.SendID)},        //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "le_paris", Value: core.StringValue(report.AtLocal)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "canal", Value: nullableTextValue(report.Channel)},   //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "marque", Value: nullableTextValue(report.Mark)},     //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "mandat", Value: nullableTextValue(report.Mandate)},  //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "message", Value: ptrIntValue(report.MessageID)},     //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "simule", Value: core.BoolValue(report.Simulated)},   //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "http", Value: ptrIntValue(report.Http)},
		core.Field{Key: "texte", Value: nullableTextValue(report.Text)}, //nolint:misspell // internal key, translated at the boundary
		core.Field{Key: "rapport", Value: core.ObjectValue(core.NewOrderedObject( //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "apres_chaque", Value: core.BoolValue(report.Reports.AfterEach)}, //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "quotidien", Value: core.BoolValue(report.Reports.Daily)},        //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "hebdo", Value: core.BoolValue(report.Reports.Weekly)},           //nolint:misspell // internal key, translated at the boundary
		))},
	))
}
