// The report of one collection pass, as `collecte.executer` returns it (counts and identifiers only, never the text of
// a message). The keys are the internal ones, translated at the boundary like every native answer.
package main

import (
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// collectReport is the report of one pass of one account.
func collectReport(result store.PassReport) core.OrderedObject {
	report := core.NewOrderedObject(
		fld("passe_id", core.IntValue(result.PassID)), //nolint:misspell // internal key, translated at the boundary
		fld("messages", collectMessages(result)),
		fld("nouveaux_a_traiter", core.IntValue(int64(result.NewToHandle))),  //nolint:misspell // internal key, translated at the boundary
		fld("personnes_creees", core.IntValue(int64(result.PersonsCreated))), //nolint:misspell // internal key, translated at the boundary
		fld("canaux", core.IntValue(int64(result.ChannelsCount))),            //nolint:misspell // internal key, translated at the boundary
		fld("chats_chauds", core.IntValue(int64(result.HotChats))),           //nolint:misspell // internal key, translated at the boundary
		fld("reveils", collectWakeupLines(result.Wakeups)),                   //nolint:misspell // internal key, translated at the boundary
		fld("reportes", collectPostponed(result.Postponed)),                  //nolint:misspell // internal key, translated at the boundary
		fld("mode", core.StringValue(result.Mode)),
		fld("amorcage", core.BoolValue(result.Seed)), //nolint:misspell // internal key, translated at the boundary
	)
	if result.Error != "" {
		report.Set("erreur", core.StringValue(result.Error)) //nolint:misspell // internal key, translated at the boundary
	} else {
		report.Set("erreur", core.NullValue()) //nolint:misspell // internal key, translated at the boundary
	}
	report.Set("avertissements", core.IntValue(int64(result.WarningsCount)))         //nolint:misspell // internal key, translated at the boundary
	report.Set("sections_initiales", stringListValue(result.InitialSections))        //nolint:misspell // internal key, translated at the boundary
	report.Set("signes", collectSignals(result.Signals))                             //nolint:misspell // internal key, translated at the boundary
	report.Set("tours_conversation", core.IntValue(int64(result.ConversationTurns))) //nolint:misspell // internal key, translated at the boundary
	if result.Indexing != nil {
		report.Set("indexation", *result.Indexing) //nolint:misspell // internal key, translated at the boundary
	}
	return report
}

// collectMessages is the `messages` block: what the pass inserted, found again, moved, and its events and reactions.
// A pass that read nothing (its collection failed) has no reactions block.
func collectMessages(result store.PassReport) core.Value {
	counts := result.Messages
	obj := core.NewOrderedObject(
		fld("inseres", core.IntValue(int64(counts.Inserted))),         //nolint:misspell // internal key, translated at the boundary
		fld("deja_connus", core.IntValue(int64(counts.AlreadyKnown))), //nolint:misspell // internal key, translated at the boundary
		fld("deplaces", core.IntValue(int64(counts.Moved))),           //nolint:misspell // internal key, translated at the boundary
		fld("amorces", core.IntValue(int64(counts.Seeded))),           //nolint:misspell // internal key, translated at the boundary
		fld("de_titulaire", core.IntValue(int64(counts.FromOwner))),   //nolint:misspell // internal key, translated at the boundary
		fld("evenements", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("nouveau", core.IntValue(int64(result.Events.New))),          //nolint:misspell // internal key, translated at the boundary
			fld("modifie", core.IntValue(int64(result.Events.Modified))),     //nolint:misspell // internal key, translated at the boundary
			fld("inchange", core.IntValue(int64(result.Events.Unchanged))))), //nolint:misspell // internal key, translated at the boundary
	)
	if !strings.HasPrefix(result.Error, "ECHEC") { //nolint:misspell // stored error prefix shared with Python
		obj.Set("reactions", objectOf(
			fld("ajoutees", core.IntValue(int64(result.Reactions.Added))),         //nolint:misspell // internal key, translated at the boundary
			fld("retirees", core.IntValue(int64(result.Reactions.Removed))),       //nolint:misspell // internal key, translated at the boundary
			fld("du_titulaire", core.IntValue(int64(result.Reactions.FromOwner))), //nolint:misspell // internal key, translated at the boundary
			fld("clos", int64ListValue(result.Reactions.Closed))))                 //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// collectWakeupLines is the `reveils` list: one line per wake-up the pass created, merged or re-signaled.
func collectWakeupLines(lines []store.WakeupReportLine) core.Value {
	items := make([]core.Value, len(lines))
	for i, line := range lines {
		obj := core.NewOrderedObject(
			fld("reveil_id", core.IntValue(line.WakeupID)), //nolint:misspell // internal key, translated at the boundary
			fld("motif", core.StringValue(line.Reason)),    //nolint:misspell // internal key, translated at the boundary
			fld("detail", core.StringValue(line.Detail)),   //nolint:misspell // internal key, translated at the boundary
			fld("messages", core.IntValue(int64(line.Messages))),
			fld("fusionne_dans_ouvert", core.BoolValue(line.MergedIntoOpen)), //nolint:misspell // internal key, translated at the boundary
		)
		if line.SignalStatus != "" {
			obj.Set("signe", core.StringValue(line.SignalStatus)) //nolint:misspell // internal key, translated at the boundary
		}
		items[i] = core.ObjectValue(obj)
	}
	return core.ListValue(items)
}

// collectPostponed is the postponed-conversations list: the conversations postponed, counts and dates only.
func collectPostponed(postponed []store.PostponedSummary) core.Value {
	items := make([]core.Value, len(postponed))
	for i, p := range postponed {
		items[i] = objectOf(
			fld("canal_id", core.IntValue(p.ChannelID)), //nolint:misspell // internal key, translated at the boundary
			fld("messages", core.IntValue(int64(p.Messages))),
			fld("reporte_le", core.StringValue(p.PostponedAt)),         //nolint:misspell // internal key, translated at the boundary
			fld("dernier_recu_le", core.StringValue(p.LastReceivedAt))) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ListValue(items)
}

// collectSignals is the `signes` list: the delivery of each wake-up signal.
func collectSignals(signals []store.SignalOutcome) core.Value {
	items := make([]core.Value, len(signals))
	for i, s := range signals {
		items[i] = objectOf(fld("reveil_id", core.IntValue(s.WakeupID)), fld("ok", core.BoolValue(s.OK))) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ListValue(items)
}
