// The native `visum collection` commands: `collection state` (from `cmd_etat` of
// `services_collecte.py`), `collection backfill-accounts` (from `comptes_reprendre` of
// `services_comptes.py`), `collection seed` (from `cmd_amorcer`, collection_seed.go) and
// `collection history` (from `cmd_historique`, collection_history.go).
package main

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// collectionStateLeaf is `collection state`.
func collectionStateLeaf() verbDecl {
	return verbDecl{
		internal: "collecte etat", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options: []optDecl{
				{flag: "--passes", dest: "passes", kind: optInt, help: "arg.passes"},
			},
		},
		native: collectionStateVerb,
	}
}

// collectionFillGapsLeaf is `collection fill-gaps`.
func collectionFillGapsLeaf() verbDecl {
	return verbDecl{
		internal: "collecte remplir-trous", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--gap", dest: "gap", kind: optText, help: "arg.collecte remplir-trous.trou", metavar: "ID"},                     //nolint:misspell // internal dest name
			{flag: "--budget-seconds", dest: "budget_sec", kind: optInt, help: "arg.collecte remplir-trous.budget", metavar: "SEC"}, //nolint:misspell // internal dest name
			{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.collecte remplir-trous.a-sec"},                             //nolint:misspell // internal dest name
		}},
		native: collectionFillGapsVerb,
	}
}

// collectionBackfillAccountsLeaf is `collection backfill-accounts`.
func collectionBackfillAccountsLeaf() verbDecl {
	return verbDecl{
		internal: "collecte comptes-reprendre", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			options: []optDecl{
				{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"},
				{flag: "--apply", dest: "appliquer", kind: optFlag, help: "arg.collecte comptes-reprendre.appliquer"},
			},
		},
		native: collectionBackfillVerb,
	}
}

// collectionSeedLeaf is `collection seed`.
func collectionSeedLeaf() verbDecl {
	return verbDecl{
		internal: "collecte amorcer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"},                                                      //nolint:misspell // internal dest name
			{flag: "--space", dest: "espace", kind: optText, help: "arg.espace"},                                                        //nolint:misspell // internal dest name
			{flag: "--category", dest: "categorie", kind: optChoice, choices: []string{"perso", "pro", "autre"}, help: "arg.categorie"}, //nolint:misspell // internal dest name and stored category values, shared with Python
			{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},                                                      //nolint:misspell // internal dest name
			{flag: "--tool", dest: "outil", kind: optText, help: "arg.outil"},                                                           //nolint:misspell // internal dest name
			{flag: "--connector", dest: "connecteur", kind: optText, help: "arg.connecteur"},                                            //nolint:misspell // internal dest name
		}},
		native: collectionSeedVerb,
	}
}

// collectionHistoryLeaf is `collection history`.
func collectionHistoryLeaf() verbDecl {
	return verbDecl{
		internal: "collecte historique", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--days", dest: "jours", kind: optInt, help: "arg.collecte historique.jours"},                                        //nolint:misspell // internal dest name
			{flag: "--until", dest: "jusqu_a", kind: optText, help: "arg.collecte historique.jusqu-a"},                                  //nolint:misspell // internal dest name
			{flag: "--chat", dest: "chat", kind: optAppendText, help: "arg.chat"},                                                       //nolint:misspell // internal dest name
			{flag: "--person", dest: "personne", kind: optText, help: "arg.collecte historique.personne"},                               //nolint:misspell // internal dest name
			{flag: "--all", dest: "tout", kind: optFlag, help: "arg.toutes"},                                                            //nolint:misspell // internal dest name
			{flag: "--only", dest: "seulement", kind: optChoice, choices: []string{"mails", "chats"}, help: "arg.seulement"},            //nolint:misspell // internal dest name
			{flag: "--budget-seconds", dest: "budget_secondes", kind: optText, convert: floatArg, help: "arg.budget-secondes"},          //nolint:misspell // internal dest name
			{flag: "--resume", dest: "reprendre", kind: optFlag, help: "arg.collecte historique.reprendre"},                             //nolint:misspell // internal dest name
			{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"},                                                      //nolint:misspell // internal dest name
			{flag: "--pause", dest: "pause", kind: optText, convert: floatArg, help: "arg.pause"},                                       //nolint:misspell // internal dest name
			{flag: "--progress", dest: "progression", kind: optFlag, help: "arg.progression"},                                           //nolint:misspell // internal dest name
			{flag: "--state", dest: "etat", kind: optFlag, help: "arg.collecte historique.etat"},                                        //nolint:misspell // internal dest name
			{flag: "--space", dest: "espace", kind: optText, help: "arg.espace"},                                                        //nolint:misspell // internal dest name
			{flag: "--category", dest: "categorie", kind: optChoice, choices: []string{"perso", "pro", "autre"}, help: "arg.categorie"}, //nolint:misspell // internal dest name and stored category values, shared with Python
			{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},                                                      //nolint:misspell // internal dest name
			{flag: "--tool", dest: "outil", kind: optText, help: "arg.outil"},                                                           //nolint:misspell // internal dest name
			{flag: "--connector", dest: "connecteur", kind: optText, help: "arg.connecteur"},                                            //nolint:misspell // internal dest name
		}},
		native: collectionHistoryVerb,
	}
}

// collectionStateVerb answers `collection state`: a read-only status of the collection.
func collectionStateVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	passesLimit := collectionPassesLimit(v)
	passes, err := native.db.RecentCollectionPasses(ctx, passesLimit)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	cursors, err := collectionCursors(native)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	hot, err := native.db.HotChannels(ctx, nowISO(native))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	reactive, err := native.db.ReactiveChannels(ctx, nowISO(native))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	openWakeups, err := native.db.OpenWakeupCount(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	errorTexts, err := native.db.RecentPassErrorTexts(ctx, 10)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	coverage, err := native.db.AccountCoverage(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	gaps, err := native.db.RecentCollectionGaps(ctx, native.now)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	mode, _, err := native.db.Setting(ctx, "mode_collecte") //nolint:misspell // stored setting name shared with Python
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if mode == "" {
		mode = "reel" //nolint:misspell // stored setting value shared with Python
	}
	data := objectOf(
		fld("mode_collecte", core.StringValue(mode)),                     //nolint:misspell // internal key, translated at the boundary
		fld("dans_le_creneau", core.BoolValue(collectionInSlot(native))), //nolint:misspell // internal key, translated at the boundary
		fld("passes", collectionPassesValue(native, passes)),
		fld("curseurs", cursors), //nolint:misspell // internal key, translated at the boundary
		fld("comptes", accountCoverageValue(native, coverage)),
		fld("chats_chauds", hotChannelsValue(native, hot)), //nolint:misspell // internal key, translated at the boundary
		fld("canaux_reactifs", reactiveChannelsValue(native, reactive)),
		fld("reveils_ouverts", core.IntValue(openWakeups)),
		fld("echecs_consecutifs", core.IntValue(int64(core.LeadingFailures(nilSafeTexts(errorTexts))))),
		fld("gaps", collectionGapsValue(gaps, native.rt.loc, nowISO(native))),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// collectionPassesLimit reads --passes the way the reference does: absent or 0 means the default 10.
func collectionPassesLimit(v *leafValues) int64 {
	n, ok := v.intValue("passes")
	if !ok || n == 0 {
		return 10
	}
	return n
}

// collectionInSlot reports whether the call stands in the general collection window (`_creneau`).
func collectionInSlot(native nativeRead) bool {
	start, end, weekdaysOnly, err := core.CollectionWindow(native.conf)
	if err != nil {
		return false
	}
	return core.InWindow(native.now, native.rt.loc, start, end, weekdaysOnly)
}

// collectionCursors reads the `etat` cursor row of the active account and builds the cursors block.
func collectionCursors(native nativeRead) (core.Value, error) {
	ctx := context.Background()
	system := activeSystemOf(native.conf)
	accountID, err := native.db.ActiveAccountID(ctx, activeAccountSlugs(native.conf, system))
	if err != nil {
		return core.Value{}, err
	}
	cursors, row, err := native.db.ReadCursors(ctx, system, accountID)
	if err != nil {
		return core.Value{}, err
	}
	maj := core.NullValue()
	if row != nil && row.UpdatedAt != "" {
		maj = localTextValue(&row.UpdatedAt, native.rt.loc)
	}
	notes := core.NewOrderedObject()
	for _, ref := range sortedCursorKeys(cursors["notes"]) {
		first := core.NullValue()
		if list, ok := cursorNotesLists(cursors["notes"])[ref]; ok && len(list) > 0 {
			first = rawJSONValue(list[0])
		}
		notes.Set(ref, first)
	}
	limits := []core.Value{}
	for _, limit := range stringList(cursors["limites_signalees"]) {
		limits = append(limits, core.StringValue(limit))
	}
	return objectOf(
		fld("mails_vus", core.IntValue(int64(len(stringList(cursors["mails_vus"]))))),
		fld("chats", core.IntValue(int64(conversationCount(cursors["chats"])))),
		fld("canaux_equipe", core.IntValue(int64(len(objectKeys(cursors["canaux_equipe"]))))),
		fld("evenements", core.IntValue(int64(len(objectKeys(cursors["agenda"]))))),
		fld("notes", core.ObjectValue(notes)),
		fld("limites_signalees", core.ListValue(limits)),
		fld("maj", maj),
	), nil
}

// collectionPassesValue builds the passes block: newest first, with the pass kind from the stored
// connector label and the error text truncated to 200 characters.
func collectionPassesValue(native nativeRead, passes []store.CollectionPass) core.Value {
	items := make([]core.Value, len(passes))
	for i, pass := range passes {
		duration := core.NullValue()
		if pass.End != nil && pass.Start != nil {
			start, serr := core.ParseUTC(*pass.Start)
			end, eerr := core.ParseUTC(*pass.End)
			if serr == nil && eerr == nil {
				duration = core.IntValue(int64(end.Sub(start).Seconds()))
			}
		}
		kind := "mails"
		if strings.HasSuffix(pass.Connector, ":teams") {
			kind = "teams"
		}
		errors := core.NullValue()
		if pass.Errors != nil {
			if truncated := truncateText(*pass.Errors, 200); truncated != "" {
				errors = core.StringValue(truncated)
			}
		}
		items[i] = objectOf(
			fld("id", core.IntValue(pass.ID)),
			fld("debut", localTextValue(pass.Start, native.rt.loc)), //nolint:misspell // internal key, translated at the boundary
			fld("duree_s", duration),
			fld("mode", nullableTextValue(pass.Mode)),
			fld("genre", core.StringValue(kind)), //nolint:misspell // internal enum key, translated at the boundary
			fld("nouveaux", core.IntValue(pass.New)),
			fld("erreurs", errors),
		)
	}
	return core.ListValue(items)
}

// hotChannelsValue builds the hot chats block.
func hotChannelsValue(native nativeRead, channels []store.StateHotChannel) core.Value {
	items := make([]core.Value, len(channels))
	for i, channel := range channels {
		items[i] = objectOf(
			fld("canal_id", core.IntValue(channel.ID)),
			fld("type", core.StringValue(channel.Type)),
			fld("chaud_jusqu_a", localTextValue(channel.HotUntil, native.rt.loc)),
		)
	}
	return core.ListValue(items)
}

// reactiveChannelsValue builds the reactive channels block.
func reactiveChannelsValue(native nativeRead, channels []store.StateReactiveChannel) core.Value {
	items := make([]core.Value, len(channels))
	for i, channel := range channels {
		items[i] = objectOf(
			fld("canal_id", core.IntValue(channel.ID)),
			fld("type", core.StringValue(channel.Type)),
			fld("reactif_jusqu_a", localTextValue(channel.ReactiveUntil, native.rt.loc)),
		)
	}
	return core.ListValue(items)
}

// accountCoverageValue builds the accounts coverage block.
func accountCoverageValue(native nativeRead, accounts []store.CoverageAccount) core.Value {
	items := make([]core.Value, len(accounts))
	for i, account := range accounts {
		items[i] = objectOf(
			fld("compte", core.StringValue(account.Account)),
			fld("provider", core.StringValue(account.Provider)),
			fld("couvert_depuis", localTextValue(account.CoveredSince, native.rt.loc)),
			fld("messages", core.IntValue(account.MessagesCount)),
		)
	}
	return core.ListValue(items)
}

// collectionBackfillVerb answers `collection backfill-accounts`: dry run by default, --apply writes.
func collectionBackfillVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	dryRun, apply := v.flag("a_sec"), v.flag("appliquer")
	if dryRun && apply {
		return failUsage(native, internal, native.rt.tr.M("msg.services_comptes.dry_run_or_apply"),
			wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	var plan core.BackfillPlan
	var err error
	if apply {
		plan, err = native.db.ApplyAccountBackfill(ctx, v.globals.actor)
	} else {
		plan, err = native.db.ReadAccountBackfill(ctx)
	}
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	corrected := map[string]int64{
		"canaux":     int64(len(plan.Channels)),
		"evenements": int64(len(plan.Events)),
		"envois":     int64(len(plan.Sends)),
		"liens":      int64(len(plan.Links)),
	}
	total := corrected["canaux"] + corrected["evenements"] + corrected["envois"] + corrected["liens"]
	message := native.rt.tr.T("msg.services_comptes.dry_run", core.IntParam("n", total))
	if apply {
		message = native.rt.tr.T("msg.services_comptes.applied", core.IntParam("n", total))
	}
	data := objectOf(
		fld("a_sec", core.BoolValue(!apply)), //nolint:misspell // internal key, translated at the boundary
		fld("corriges", objectOf(
			fld("canaux", core.IntValue(corrected["canaux"])),
			fld("evenements", core.IntValue(corrected["evenements"])),
			fld("envois", core.IntValue(corrected["envois"])),
			fld("liens", core.IntValue(corrected["liens"])),
		)),
		fld("sans_compte", objectOf(
			fld("canaux", core.IntValue(plan.WithoutAccount["canaux"])),
			fld("evenements", core.IntValue(plan.WithoutAccount["evenements"])),
			fld("envois", core.IntValue(plan.WithoutAccount["envois"])),
		)),
		fld("message", core.StringValue(message)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// nilSafeTexts turns nullable texts into strings, nil becoming the empty one.
func nilSafeTexts(texts []*string) []string {
	out := make([]string, len(texts))
	for i, text := range texts {
		if text != nil {
			out[i] = *text
		}
	}
	return out
}

// stringList decodes a JSON string array cursor section, nil when absent.
func stringList(raw json.RawMessage) []string {
	if raw == nil {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// objectKeys lists the keys of a JSON object cursor section.
func objectKeys(raw json.RawMessage) []string {
	var out map[string]json.RawMessage
	if raw == nil || json.Unmarshal(raw, &out) != nil {
		return nil
	}
	keys := make([]string, 0, len(out))
	for key := range out {
		keys = append(keys, key)
	}
	return keys
}

// conversationCount counts the conversations of the chats cursor section.
func conversationCount(raw json.RawMessage) int {
	return len(slices.DeleteFunc(objectKeys(raw), func(key string) bool { return key == core.CursorFloorKey }))
}

// cursorNotesLists is the decoded notes cursor section: one list per chat ref.
func cursorNotesLists(raw json.RawMessage) map[string][]json.RawMessage {
	out := map[string][]json.RawMessage{}
	if raw == nil || json.Unmarshal(raw, &out) != nil {
		return map[string][]json.RawMessage{}
	}
	return out
}

// sortedCursorKeys lists the keys of a JSON object cursor section, sorted.
func sortedCursorKeys(raw json.RawMessage) []string {
	keys := objectKeys(raw)
	slices.Sort(keys)
	return keys
}

// truncateText cuts a text at max characters (Python string slicing).
func truncateText(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
