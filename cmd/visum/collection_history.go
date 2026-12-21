// The native `collection history` command (from `cmd_historique` of `assistant/services_collecte.py`): the
// read-only backfill of the past of an account. `--status` answers a pure read of the saved cursors; the run
// itself validates its options the way the reference does, refuses a connector that reads no history by name,
// and hands the whole line to Python before anything is written when the target account depends on a connector
// the Go registry does not hold. The report holds counts only, and `--progress` emits one JSON
// line of counts on stderr.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// collectionHistoryVerb answers `collection history` (`cmd_historique`).
func collectionHistoryVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	if v.flag("etat") { //nolint:misspell // internal dest name, translated at the boundary
		return collectionHistoryStatus(native, internal, wantJSON, stdout, stderr)
	}
	tr := native.rt.tr
	// the three ways to choose what to backfill are exclusive
	chosen := 0
	if len(v.all("chat")) > 0 {
		chosen++
	}
	if v.has("personne") { //nolint:misspell // internal dest name
		chosen++
	}
	if v.flag("tout") { //nolint:misspell // internal dest name
		chosen++
	}
	if chosen > 1 {
		return failUsage(native, internal, tr.T("msg.services_collecte.exclusive_filters"), wantJSON, stdout, stderr)
	}
	daysCount, daysGiven := v.intValue("jours") //nolint:misspell // internal dest name
	if !daysGiven {
		daysCount = core.HistoryDefaultDays
	}
	if daysCount < 1 || daysCount > 800 {
		return failUsage(native, internal, tr.T("msg.services_collecte.days_range"), wantJSON, stdout, stderr)
	}
	days := int(daysCount) // bounded above, so the cast cannot narrow
	until, err := historyUntil(native, v)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if until != "" && !historyWindowMoves(nowISO(native), days, until) {
		return failUsage(native, internal, tr.T("msg.services_collecte.history_empty_window"), wantJSON, stdout, stderr)
	}
	personID, err := historyPersonID(native, v, ctx)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return collectionHistoryRun(native, v, internal, wantJSON, stdout, stderr, ctx, historyOptions{
		days: days, until: until, personID: personID,
	})
}

// historyOptions is the run as the command line asked it, after validation.
type historyOptions struct {
	days     int
	until    string
	personID *int64
}

// collectionHistoryStatus answers `--status`: the cursors of the backfill by state, a pure read.
func collectionHistoryStatus(native nativeRead, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	status, err := native.db.HistoryStatusOf(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	states := core.NewOrderedObject()
	stateNames := make([]string, 0, len(status.ByState))
	for state := range status.ByState {
		stateNames = append(stateNames, state)
	}
	slices.Sort(stateNames)
	for _, state := range stateNames {
		states.Set(state, core.IntValue(int64(status.ByState[state])))
	}
	updated := core.NullValue()
	if status.Updated != "" {
		updated = localTextValue(&status.Updated, native.rt.loc)
	}
	data := objectOf(
		fld("sources", core.IntValue(int64(status.Sources))),
		fld("par_etat", core.ObjectValue(states)),                      //nolint:misspell // internal key, translated at the boundary
		fld("messages_lus", core.IntValue(int64(status.Read))),         //nolint:misspell // internal key, translated at the boundary
		fld("messages_inseres", core.IntValue(int64(status.Inserted))), //nolint:misspell // internal key, translated at the boundary
		fld("derniere_maj", updated),                                   //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// collectionHistoryRun resolves the target account, hands the line to Python when its connector is not ported,
// refuses a connector that reads no history, then runs the backfill.
func collectionHistoryRun(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer, ctx context.Context, o historyOptions) int {
	tr := native.rt.tr
	spaces, err := core.ReadSpaces(native.conf)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	bySlug := map[string]core.Espace{}
	for _, space := range spaces.Spaces {
		bySlug[space.Slug] = space
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	registry, err := newConnectorRegistry(tr, trial == "1")
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	// the hand-over is decided before anything is written: a connector the registry does not hold, or several
	// accounts among which the reference picks its own, answers in Python
	filter := core.AccountFilter{Space: v.text("espace"), Category: v.text("categorie"), //nolint:misspell // internal dest names
		Account: v.text("compte"), Tool: v.text("outil"), Connector: v.text("connecteur")} //nolint:misspell // internal dest names
	accounts := core.FilterAccounts(spaces.Accounts, bySlug, filter, true)
	ported := map[string]bool{}
	for _, name := range registry.Names() {
		ported[name] = true
	}
	if len(accounts) != 1 || !ported[accounts[0].Provider] {
		return handToPython(native, v, stdout, stderr)
	}
	account := accounts[0]
	conn, err := openConnector(native.db, registry, account.Provider, &account, connectors.Environment{
		Config: native.conf, Clock: collectClock{}, Translator: tr, Transport: processTransport()})
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	abilities := core.HistoryAbilities{Bound: boundAbilityOf(conn)}
	if chats, ok := conn.(core.ConnectorHistoryChats); ok {
		abilities.Chats = chats
	}
	if mails, ok := conn.(core.ConnectorHistoryMails); ok {
		abilities.Mails = mails
	}
	seulement := v.choice("seulement") //nolint:misspell // internal dest name
	if !abilities.Any() || (seulement == "mails" && abilities.Mails == nil) ||
		(seulement == "chats" && abilities.Chats == nil) {
		reason := tr.T("msg.services_collecte.no_history_backfill", //nolint:misspell // catalogue key shared with Python
			core.StringParam("connecteur", conn.Capabilities().Source)) //nolint:misspell // internal param name shared with Python
		return writeAppFailure(native, internal, &core.AppError{Code: "externe", Reason: reason}, //nolint:misspell // internal error code, translated at the boundary
			wantJSON, stdout, stderr)
	}
	return collectionHistoryExecute(native, v, internal, wantJSON, stdout, stderr, ctx, o, conn, abilities, spaces, account)
}

// boundAbilityOf is the collection bound of a connector, nil when it reads none.
func boundAbilityOf(conn core.ConnectorRead) core.ConnectorHistoryBound {
	bound, ok := conn.(core.ConnectorHistoryBound)
	if !ok {
		return nil
	}
	return bound
}

// collectionHistoryExecute syncs the spaces, then runs the backfill and answers its report.
func collectionHistoryExecute(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer, ctx context.Context, o historyOptions, conn core.ConnectorRead,
	abilities core.HistoryAbilities, spaces core.SpaceAccounts, account core.Compte) int {
	dryRun := v.flag("a_sec") //nolint:misspell // internal dest name
	var accountID, spaceID int64
	if dryRun {
		// a dry run writes nothing, so the upsert of the spaces is skipped: the ids of the existing rows are
		// resolved by a pure read instead (the reference reads its account row there too), and stay zero
		// when the account has no row yet.
		var rerr error
		accountID, spaceID, _, rerr = native.db.HistoryAccountIDs(ctx, account.Slug)
		if rerr != nil {
			return failUsage(native, internal, rerr.Error(), wantJSON, stdout, stderr)
		}
	} else {
		synced, err := native.db.SyncSpaceAccounts(ctx, spaces)
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		accountID, spaceID = synced.Accounts[account.Slug].AccountID, synced.Accounts[account.Slug].SpaceID
	}
	var accountIDPtr, spaceIDPtr *int64
	if accountID != 0 {
		accountIDPtr = &accountID
	}
	if spaceID != 0 {
		spaceIDPtr = &spaceID
	}
	owner := historyOwnerOrEmpty(ctx, conn)
	seulement := v.choice("seulement") //nolint:misspell // internal dest name
	cfg := store.HistoryConfig{
		System: conn.Capabilities().Source, AccountID: accountIDPtr, SpaceID: spaceIDPtr, CursorAccountID: accountID,
		Days: o.days, UntilISO: o.until, ChatRefs: v.all("chat"), PersonID: o.personID,
		WantsChats: seulement != "mails", WantsMails: seulement != "chats", //nolint:misspell // internal dest name
		BudgetSec: floatOpt(v.text("budget_secondes")), //nolint:misspell // internal dest name
		DryRun:    dryRun, Resume: v.flag("reprendre"), //nolint:misspell // internal dest name
		PauseSec: floatOr(v.text("pause"), 0), Progress: v.flag("progression"), //nolint:misspell // internal dest names
		Now: nowISO(native), Monotonic: func() float64 { return float64(time.Now().UnixNano()) / 1e9 },
		Sleep: func(_ context.Context, pause time.Duration) error {
			time.Sleep(pause)
			return nil
		},
		OwnerAddresses: owner.Addresses, OwnerPhones: owner.Phones,
		DefaultCountryCode: native.conf.Opt("general", "default_country_code"),
		DefaultMark:        native.conf.Opt("general", "marque_defaut"), //nolint:misspell // stored setting name shared with Python
		WriteJournal:       readWriteJournal(), Location: native.rt.loc, Translator: native.rt.tr,
	}
	if cfg.Progress {
		cfg.OnProgress = func(running store.HistoryReport) {
			writeHistoryProgress(running, native, stderr)
		}
	}
	report, err := native.db.RunHistory(ctx, cfg, abilities)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return historyAnswer(native, internal, report, wantJSON, stdout, stderr)
}

// historyOwnerOrEmpty reads the owner's addresses and phones for attribution, returning an empty account
// when the read fails so `collection history` continues and reports per-source failures like Python's
// `collecte.adresses_titulaire` / `telephones_titulaire`.
func historyOwnerOrEmpty(ctx context.Context, conn core.ConnectorRead) core.SourceAccount {
	owner, err := conn.Owner(ctx)
	if err != nil {
		return core.SourceAccount{}
	}
	return owner
}

// historySourcesBlock is the `sources` block of a report.
func historySourcesBlock(report store.HistoryReport) core.Value {
	return objectOf(
		fld("total", core.IntValue(int64(report.Sources.Total))),
		fld("faites", core.IntValue(int64(report.Sources.Done))),                //nolint:misspell // internal key, translated at the boundary
		fld("reprises", core.IntValue(int64(report.Sources.Resumed))),           //nolint:misspell // internal key, translated at the boundary
		fld("sautees", core.IntValue(int64(report.Sources.Skipped))),            //nolint:misspell // internal key, translated at the boundary
		fld("illisibles_403", core.IntValue(int64(report.Sources.Unreadable))),  //nolint:misspell // internal key, translated at the boundary
		fld("en_echec", core.IntValue(int64(report.Sources.Failed))),            //nolint:misspell // internal key, translated at the boundary
		fld("hors_fenetre", core.IntValue(int64(report.Sources.OutsideWindow))), //nolint:misspell // internal key, translated at the boundary
		fld("restantes", core.IntValue(int64(report.Sources.Remaining))),        //nolint:misspell // internal key, translated at the boundary
	)
}

// historyMessagesBlock is the `messages` block of a report, its insert key named by the mode.
func historyMessagesBlock(report store.HistoryReport, dryRun bool) core.Value {
	inserted := "inseres" //nolint:misspell // internal key, translated at the boundary
	if dryRun {
		inserted = "a_inserer" //nolint:misspell // internal key, translated at the boundary
	}
	return objectOf(
		fld("lus", core.IntValue(int64(report.Messages.Read))),                               //nolint:misspell // internal key, translated at the boundary
		fld(inserted, core.IntValue(int64(report.Messages.Inserted))),                        //nolint:misspell // internal key, translated at the boundary
		fld("deja_connus", core.IntValue(int64(report.Messages.AlreadyKnown))),               //nolint:misspell // internal key, translated at the boundary
		fld("hors_fenetre", core.IntValue(int64(report.Messages.OutsideWindow))),             //nolint:misspell // internal key, translated at the boundary
		fld("laisses_a_la_collecte", core.IntValue(int64(report.Messages.LeftToCollection))), //nolint:misspell // internal key, translated at the boundary
		fld("erreurs", core.IntValue(int64(report.Messages.Errors))),                         //nolint:misspell // internal key, translated at the boundary
	)
}

// historyReportObject assembles the internal report object in the exact insertion order of
// `assistant/historique.py:executer`.
func historyReportObject(native nativeRead, report store.HistoryReport) core.OrderedObject {
	tr := native.rt.tr
	dryRun := report.Mode == "a_sec" //nolint:misspell // report value shared with Python
	since := report.StartISO
	persons := "personnes_creees"         //nolint:misspell // internal key, translated at the boundary
	recipients := "destinataires_ajoutes" //nolint:misspell // internal key, translated at the boundary
	if dryRun {
		persons = "personnes_a_creer"          //nolint:misspell // internal key, translated at the boundary
		recipients = "destinataires_a_ajouter" //nolint:misspell // internal key, translated at the boundary
	}
	data := core.NewOrderedObject(
		fld("mode", core.StringValue(report.Mode)), //nolint:misspell // internal key, translated at the boundary
		fld("jours", core.IntValue(int64(report.Days))),
		fld("depuis", localTextValue(&since, native.rt.loc)), //nolint:misspell // internal key, translated at the boundary
		fld("sources", historySourcesBlock(report)),
		fld("messages", historyMessagesBlock(report, dryRun)), //nolint:misspell // internal key, translated at the boundary
		fld(persons, core.IntValue(int64(report.PersonsCreated))),
		fld(recipients, core.IntValue(int64(report.Recipients))),
		fld("appels_connecteur", core.IntValue(int64(report.ConnectorCalls))), //nolint:misspell // internal key, translated at the boundary
		fld("arret", core.StringValue(report.Stop)),                           //nolint:misspell // internal key, translated at the boundary
		fld("termine", core.BoolValue(report.Finished)),                       //nolint:misspell // internal key, translated at the boundary
	)
	if dryRun {
		data.Set("note", core.StringValue(tr.T("msg.historique.dry_run_note")))
	}
	if report.UntilISO != "" {
		until := report.UntilISO
		data.Set("jusqu_a", localTextValue(&until, native.rt.loc)) //nolint:misspell // internal key, translated at the boundary
	}
	if report.ChatListError != "" {
		data.Set("erreur_liste_chats", core.StringValue(report.ChatListError)) //nolint:misspell // internal key, translated at the boundary
	}
	if report.ChatListTruncated {
		data.Set("liste_chats_tronquee", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(report.WriteErrors) > 0 {
		lines := make([]core.Value, 0, len(report.WriteErrors))
		for _, name := range report.WriteErrors {
			lines = append(lines, core.StringValue(name))
		}
		data.Set("erreurs_ecriture", core.ListValue(lines)) //nolint:misspell // internal key, translated at the boundary
	}
	if report.CorrectedSenders > 0 {
		data.Set("emetteurs_corriges", core.IntValue(int64(report.CorrectedSenders))) //nolint:misspell // internal key, translated at the boundary
	}
	data.Set("duree_s", core.FloatValue(report.ElapsedSec)) //nolint:misspell // internal key, translated at the boundary
	data.Set("fait", core.BoolValue(true))                  //nolint:misspell // internal key, translated at the boundary
	return data
}

// historyAnswer builds the report of one run, the internal keys translated at the boundary.
func historyAnswer(native nativeRead, internal string, report store.HistoryReport, wantJSON bool,
	stdout, stderr io.Writer) int {
	tr := native.rt.tr
	if report.Busy {
		data := objectOf(fld("fait", core.BoolValue(false)), //nolint:misspell // internal key, translated at the boundary
			fld("raison", core.StringValue(tr.T("msg.historique.already_running")))) //nolint:misspell // internal key, translated at the boundary
		return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, core.ObjectValue(historyReportObject(native, report)), nil, wantJSON, stdout, stderr)
}

// writeHistoryProgress writes one progress line on stderr: counts only, English keys, as the reference prints it.
func writeHistoryProgress(report store.HistoryReport, native nativeRead, stderr io.Writer) {
	dryRun := report.Mode == "a_sec"              //nolint:misspell // report value shared with Python
	line := objectOf(fld("progression", objectOf( //nolint:misspell // internal key, translated at the boundary
		fld("sources", historySourcesBlock(report)),                           //nolint:misspell // internal key, translated at the boundary
		fld("messages", historyMessagesBlock(report, dryRun)),                 //nolint:misspell // internal key, translated at the boundary
		fld("appels_connecteur", core.IntValue(int64(report.ConnectorCalls))), //nolint:misspell // internal key, translated at the boundary
	)))
	encoded, err := json.Marshal(core.Translate(line, native.rt.tr))
	if err != nil {
		return
	}
	_, _ = fmt.Fprintln(stderr, string(encoded))
}

// historyUntil reads `--until`: a date or a timestamp, read in the local zone, UTC ISO. A value that does not
// parse is the usage refusal of the reference, its message included.
func historyUntil(native nativeRead, v *leafValues) (string, error) {
	raw := strings.TrimSpace(v.text("jusqu_a")) //nolint:misspell // internal dest name
	if raw == "" {
		return "", nil
	}
	until, err := core.HumanToUTCISO(raw, native.rt.loc)
	if err != nil {
		return "", errors.New(native.rt.tr.T("msg.services_collecte.bad_date",
			core.StringParam("option", "--until"), core.StringParam("valeur", raw)))
	}
	return until, nil
}

// historyWindowMoves says whether the bound of a run leaves a window at all.
func historyWindowMoves(nowISO string, days int, untilISO string) bool {
	start := core.HistoryWindowStart(nowISO, days)
	until, err := core.ParseUTC(untilISO)
	if err != nil {
		return true
	}
	begin, berr := core.ParseUTC(start)
	return berr != nil || until.After(begin)
}

// historyPersonID resolves `--person`, nil when it never stood.
func historyPersonID(native nativeRead, v *leafValues, ctx context.Context) (*int64, error) {
	raw := strings.TrimSpace(v.text("personne")) //nolint:misspell // internal dest name
	if raw == "" {
		return nil, nil
	}
	id, err := native.db.ResolveHistoryPerson(ctx, raw, native.rt.tr)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// floatOpt parses a float option, nil when it never stood.
func floatOpt(raw string) *float64 {
	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return nil
	}
	return &value
}

// floatOr parses a float option, the fallback when it never stood.
func floatOr(raw string, fallback float64) float64 {
	if value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil {
		return value
	}
	return fallback
}
