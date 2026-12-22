// The report of one collection pass, as `collecte.executer` returns it (counts and identifiers only, never the text of
// a message). The keys are the internal ones, translated at the boundary like every native answer.
package main

import (
	"io"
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
	if result.Error == "" {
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

// quietSummary is what a quiet pass says: one line per pass, the full report staying in the database
// (`collection state`, `collection history --passes`).
type quietSummary struct {
	done     bool
	accounts []string
	messages int64
	wakeups  int64
	errs     []string
	reason   string
}

// collectQuietSummary reads the one-line summary of a pass out of the report it answers: the accounts visited,
// the messages inserted, the wake-ups emitted, and the errors, of a single-account pass or a multi-account one.
func collectQuietSummary(data core.Value) quietSummary {
	var s quietSummary
	if data.Kind != core.ValueObject {
		return s
	}
	if v, ok := data.Object.Get("fait"); ok && v.Kind == core.ValueBool { //nolint:misspell // internal key, translated at the boundary
		s.done = v.Bool
	}
	if !s.done {
		if v, ok := data.Object.Get("raison"); ok && v.Kind == core.ValueString { //nolint:misspell // internal key, translated at the boundary
			s.reason = v.Text
		}
		return s
	}
	if v, ok := data.Object.Get("compte"); ok && v.Kind == core.ValueString { //nolint:misspell // internal key, translated at the boundary
		s.accounts = []string{v.Text}
		s.readReport(data.Object)
		return s
	}
	if v, ok := data.Object.Get("comptes"); ok && v.Kind == core.ValueList { //nolint:misspell // internal key, translated at the boundary
		for _, name := range v.List {
			if name.Kind == core.ValueString {
				s.accounts = append(s.accounts, name.Text)
			}
		}
	}
	if per, ok := data.Object.Get("par_compte"); ok && per.Kind == core.ValueObject { //nolint:misspell // internal key, translated at the boundary
		s.readAccounts(per.Object)
	}
	return s
}

// readAccounts adds to the summary what a multi-account pass carries, one block per account: its counts and,
// as `runMany` reports it, its error behind the account slug.
func (s *quietSummary) readAccounts(per core.OrderedObject) {
	for _, slug := range per.Keys() {
		report, _ := per.Get(slug)
		if report.Kind != core.ValueObject {
			continue
		}
		s.readReport(report.Object)
		if v, ok := report.Object.Get("erreur"); ok && v.Kind == core.ValueString && v.Text != "" { //nolint:misspell // internal key, translated at the boundary
			s.errs = append(s.errs, slug+" : "+v.Text)
		}
	}
}

// readReport adds to the summary what the report of one account carries: its inserted messages, its wake-ups and
// its error. A single-account pass carries the report itself, a multi-account pass one block per account.
func (s *quietSummary) readReport(report core.OrderedObject) {
	if messages, ok := report.Get("messages"); ok && messages.Kind == core.ValueObject {
		if v, ok := messages.Object.Get("inseres"); ok && v.Kind == core.ValueInt { //nolint:misspell // internal key, translated at the boundary
			s.messages += v.Int
		}
	}
	if v, ok := report.Get("reveils"); ok && v.Kind == core.ValueList { //nolint:misspell // internal key, translated at the boundary
		s.wakeups += int64(len(v.List))
	}
	if v, ok := report.Get("erreur"); ok && v.Kind == core.ValueString && v.Text != "" && len(s.accounts) == 1 { //nolint:misspell // internal key, translated at the boundary
		s.errs = []string{v.Text}
	}
}

// writeQuietSuccess writes the one summary line of a quiet pass, its warnings on stderr as every pass does.
func writeQuietSuccess(c *collectCall, data core.Value) int {
	tr := c.native.rt.tr
	s := collectQuietSummary(data)
	line := ""
	if !s.done {
		line = tr.T("msg.services_collecte.quiet_nothing", core.StringParam("raison", s.reason)) //nolint:misspell // internal param name
	} else {
		errs := tr.T("msg.services_collecte.quiet_none")
		if len(s.errs) > 0 {
			errs = strings.Join(s.errs, "; ")
		}
		line = tr.T("msg.services_collecte.quiet_pass",
			core.StringParam("comptes", strings.Join(s.accounts, ", ")),
			core.IntParam("messages", s.messages),
			core.IntParam("reveils", s.wakeups), //nolint:misspell // internal param name
			core.StringParam("erreurs", errs))   //nolint:misspell // internal param name
	}
	if _, err := io.WriteString(c.stdout, line+"\n"); err != nil {
		return exitCrash
	}
	for _, warning := range c.warnings {
		if _, err := io.WriteString(c.stderr, "! "+warning+"\n"); err != nil {
			return exitCrash
		}
	}
	return exitOK
}
