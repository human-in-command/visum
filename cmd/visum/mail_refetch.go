// Both refetch commands are dry runs by default (nothing written, no backup); --apply backs the database up first,
// then writes only what a concurrent collection cannot have changed.

package main

import (
	"context"
	"io"
	"math"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func refetchOptions(keys string, account bool) []optDecl {
	options := []optDecl{}
	if account {
		options = append(options, optDecl{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"}) //nolint:misspell // internal dest name
	}
	return append(options,
		optDecl{flag: "--since", dest: "depuis", kind: optText, help: keys + ".depuis"},       //nolint:misspell // internal dest name
		optDecl{flag: "--limit", dest: "limite", kind: optInt, help: keys + ".limite"},        //nolint:misspell // internal dest name
		optDecl{flag: "--apply", dest: "appliquer", kind: optFlag, help: keys + ".appliquer"}, //nolint:misspell // internal dest name
	)
}

func refetchLimit(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (int, int, bool) {
	if !v.has("limite") { //nolint:misspell // internal dest name
		return 0, 0, true
	}
	n, _ := v.intValue("limite") //nolint:misspell // internal dest name
	if n < 1 {
		reason := native.rt.tr.T("msg.services_mail.refetch_bad_limit")
		return 0, failUsage(native, internal, reason, wantJSON, stdout, stderr), false
	}
	if n > math.MaxInt32 {
		return math.MaxInt32, 0, true
	}
	return int(n), 0, true
}

// A --since without a zone is local time, as every entered date is read.
func refetchSince(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (string, int, bool) {
	value := v.text("depuis") //nolint:misspell // internal dest name
	if value == "" {
		return "", 0, true
	}
	since, err := core.HumanToUTCISO(value, native.rt.loc)
	if err != nil {
		reason := native.rt.tr.T("msg.services_mail.refetch_bad_since", core.StringParam("valeur", value)) //nolint:misspell // message key
		return "", failUsage(native, internal, reason, wantJSON, stdout, stderr), false
	}
	return since, 0, true
}

type refetchBodyKept struct {
	name     string
	provider string
	account  *core.Compte
	reader   core.ConnectorMailBodyRefetch
}

func mailRefetchBodiesVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	targets, err := sourceReadTargets(ctx, native, core.AccountFilter{})
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	var reads core.AccountReads
	var kept []refetchBodyKept
	lacking := ""
	for _, target := range targets {
		conn, err := openTrialConnector(ctx, native, target.Provider, target.Account)
		if err != nil {
			reads.Fail(targetSlug(target), err)
			continue
		}
		reader, ok := conn.(core.ConnectorMailBodyRefetch)
		if !ok {
			if lacking == "" {
				lacking = target.Provider
			}
			continue
		}
		reads.Succeed()
		kept = append(kept, refetchBodyKept{name: targetSlug(target), provider: target.Provider,
			account: target.Account, reader: reader})
	}
	if reads.NoneCapable() && lacking != "" {
		reason := native.rt.tr.T("msg.services_mail.refetch_m365_only", core.StringParam("connecteur", lacking)) //nolint:misspell // message key
		return failCode(native, internal, "externe", reason, wantJSON, stdout, stderr)                           //nolint:misspell // internal error code
	}
	if err := reads.Failure(native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	limit, code, ok := refetchLimit(native, v, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	since, code, ok := refetchSince(native, v, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	report, stops, err := runRefetchBodies(ctx, native, kept, since, limit, v.flag("appliquer")) //nolint:misspell // internal dest name
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, report, append(accountReadWarnings(native, reads), stops...), wantJSON, stdout, stderr)
}

// --apply backs the database up once, first, then writes only the bodies whose structure alone differs.
func runRefetchBodies(ctx context.Context, native nativeRead, kept []refetchBodyKept,
	since string, limit int, apply bool) (core.Value, []string, error) {
	selections, selected, err := selectRefetchAccounts(ctx, native, kept, since, limit)
	if err != nil {
		return core.Value{}, nil, err
	}
	backup := core.NullValue()
	if apply && selected > 0 {
		result, err := native.db.Backup(ctx, "", native.now, core.BackupKeepCount(0))
		if err != nil {
			return core.Value{}, nil, err
		}
		backup = core.StringValue(result.Path)
	}
	var total core.RefetchTally
	var writeErr error
	var stops []string
	remaining := 0
	perAccount := make([]core.Value, len(kept))
	for i, entry := range kept {
		var tally core.RefetchTally
		reader := entry.reader
		core.WalkRefetchBodies(selections[i],
			func(ref string) (core.MailBody, error) { return reader.ReadMailBody(ctx, ref) },
			reader.DecideMailBody, &tally,
			func(batch []core.RefetchBodyBatch) {
				if apply && writeErr == nil {
					writeErr = native.db.RewriteMailBodies(ctx, batch)
				}
			}, time.Sleep)
		if writeErr != nil {
			return core.Value{}, nil, writeErr
		}
		left := core.RefetchRemaining(len(selections[i]), core.RefetchTallySeen(tally))
		remaining += left
		total.Add(tally)
		perAccount[i] = objectOf(
			fld("compte", core.StringValue(entry.name)), //nolint:misspell // internal key, translated at the boundary
			fld("connecteur", core.StringValue(entry.provider)),
			fld("selectionnes", core.IntValue(int64(len(selections[i])))),             //nolint:misspell // internal key
			fld("reecrits", core.IntValue(int64(tally.Rewritten))),                    //nolint:misspell // internal key
			fld("inchanges", core.IntValue(int64(tally.Unchanged))),                   //nolint:misspell // internal key
			fld("modifies_a_la_source", core.IntValue(int64(tally.ModifiedAtSource))), //nolint:misspell // internal key
			fld("introuvables", core.IntValue(int64(tally.Missing))),                  //nolint:misspell // internal key
			fld("erreurs", core.IntValue(int64(tally.Errors))),
			fld("arret", nullableStopValue(tally.Stop)), //nolint:misspell // internal key
			fld("reste", core.IntValue(int64(left))),    //nolint:misspell // internal key
		)
		if len(kept) > 1 && tally.Stop != "" {
			stops = append(stops, native.rt.tr.T("msg.connecteurs.account_read_failed",
				core.StringParam("account", entry.name), core.StringParam("error", tally.Stop)))
		}
	}
	messageKey := "msg.services_mail.refetch_dry_run" //nolint:misspell // message key
	if apply {
		messageKey = "msg.services_mail.refetch_applied" //nolint:misspell // message key
	}
	message := native.rt.tr.T(messageKey, core.IntParam("n", int64(total.Rewritten))) //nolint:misspell // param name
	report := refetchBodiesValue(!apply, backup, selected, remaining, total, message)
	report.Object.Set("par_compte", core.ListValue(perAccount)) //nolint:misspell // internal key, translated at the boundary
	return report, stops, nil
}

func selectRefetchAccounts(ctx context.Context, native nativeRead, kept []refetchBodyKept,
	since string, limit int) ([][]core.RefetchBodyLine, int, error) {
	perProvider := map[string]int{}
	for _, entry := range kept {
		perProvider[entry.provider]++
	}
	seen := map[int64]bool{}
	selections := make([][]core.RefetchBodyLine, len(kept))
	selected := 0
	for i, entry := range kept {
		var accountID *int64
		if perProvider[entry.provider] > 1 && entry.account != nil {
			accountID = accountIDOf(native, *entry.account)
		}
		lines, err := native.db.MailBodyLines(ctx, entry.provider, accountID)
		if err != nil {
			return nil, 0, err
		}
		fresh := make([]core.RefetchBodyLine, 0, len(lines))
		for _, line := range lines {
			if !seen[line.ID] {
				fresh = append(fresh, line)
			}
		}
		selections[i] = core.SelectRefetchBodies(fresh, since, limit)
		for _, line := range selections[i] {
			seen[line.ID] = true
		}
		selected += len(selections[i])
	}
	return selections, selected, nil
}

// Counts and ids, never message text.
func refetchBodiesValue(dryRun bool, backup core.Value, selected, remaining int, tally core.RefetchTally,
	message string) core.Value {
	return objectOf(
		fld("a_sec", core.BoolValue(dryRun)),                                      //nolint:misspell // internal key, translated at the boundary
		fld("sauvegarde", backup),                                                 //nolint:misspell // internal key
		fld("selectionnes", core.IntValue(int64(selected))),                       //nolint:misspell // internal key
		fld("reecrits", core.IntValue(int64(tally.Rewritten))),                    //nolint:misspell // internal key
		fld("inchanges", core.IntValue(int64(tally.Unchanged))),                   //nolint:misspell // internal key
		fld("modifies_a_la_source", core.IntValue(int64(tally.ModifiedAtSource))), //nolint:misspell // internal key
		fld("introuvables", core.IntValue(int64(tally.Missing))),                  //nolint:misspell // internal key
		fld("erreurs", core.IntValue(int64(tally.Errors))),
		fld("ids_modifies_a_la_source", int64ListValue(tally.ModifiedIDs)), //nolint:misspell // internal key
		fld("ids_introuvables", int64ListValue(tally.MissingIDs)),          //nolint:misspell // internal key
		fld("echecs", refetchFailuresValue(tally.Failures)),                //nolint:misspell // internal key
		fld("arret", nullableStopValue(tally.Stop)),                        //nolint:misspell // internal key
		fld("reste", core.IntValue(int64(remaining))),                      //nolint:misspell // internal key
		fld("message", core.StringValue(message)),                          //nolint:misspell // internal key
	)
}

type refetchClassKept struct {
	account core.Compte
	conn    core.ConnectorSourceClass
}

type refetchClassSkipped struct {
	slug     string
	provider string
	reason   string
}

type refetchClassAccountReport struct {
	slug      string
	provider  string
	selected  int
	tally     core.RefetchClassTally
	remaining int
}

type refetchClassReport struct {
	dryRun     bool
	backup     *string
	selected   int
	filled     int
	byClass    map[string]int
	noClass    int
	missing    int
	errors     int
	remaining  int
	perAccount []refetchClassAccountReport
	skipped    []refetchClassSkipped
	message    string
}

func messageRefetchSourceClassVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	limit, code, ok := refetchLimit(native, v, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	since, code, ok := refetchSince(native, v, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	accounts, code, done := refetchClassAccounts(native, v, internal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	kept, skipped, code, done := refetchClassAbility(ctx, native, internal, accounts, wantJSON, stdout, stderr)
	if done {
		return code
	}
	apply := v.flag("appliquer") //nolint:misspell // internal dest name
	report, err := runRefetchClasses(ctx, native, kept, skipped, since, limit, apply)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, refetchClassValue(report), nil, wantJSON, stdout, stderr)
}

func refetchClassAccounts(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) ([]core.Compte, int, bool) {
	spaces, err := readSpacesOrConfigError(native.conf)
	if err != nil {
		return nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
	}
	bySlug := map[string]core.Espace{}
	for _, space := range spaces.Spaces {
		bySlug[space.Slug] = space
	}
	filtered := core.FilterAccounts(spaces.Accounts, bySlug,
		core.AccountFilter{Account: v.text("compte")}, true) //nolint:misspell // internal dest name
	if len(filtered) == 0 {
		reason := native.rt.tr.T("msg.connecteurs.no_active_account_matches")
		return nil, failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr), true
	}
	return filtered, 0, false
}

func refetchClassAbility(ctx context.Context, native nativeRead, internal string, accounts []core.Compte,
	wantJSON bool, stdout, stderr io.Writer) ([]refetchClassKept, []refetchClassSkipped, int, bool) {
	kept := make([]refetchClassKept, 0, len(accounts))
	skipped := make([]refetchClassSkipped, 0)
	for _, account := range accounts {
		conn, err := openTrialConnector(ctx, native, account.Provider, &account)
		if err != nil {
			return nil, nil, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), true
		}
		if reader, ok := conn.(core.ConnectorSourceClass); ok {
			kept = append(kept, refetchClassKept{account: account, conn: reader})
			continue
		}
		skipped = append(skipped, refetchClassSkipped{slug: account.Slug, provider: account.Provider,
			reason: native.rt.tr.T("msg.services_mail.source_class_unsupported", //nolint:misspell // message key
				core.StringParam("connecteur", account.Provider))})
	}
	return kept, skipped, 0, false
}

// --apply backs the database up first and writes only rows still empty.
func runRefetchClasses(ctx context.Context, native nativeRead, kept []refetchClassKept,
	skipped []refetchClassSkipped, since string, limit int, apply bool) (refetchClassReport, error) {
	tr := native.rt.tr
	report := refetchClassReport{dryRun: !apply,
		byClass: map[string]int{core.SourceClassPrimary: 0, core.SourceClassOther: 0}, skipped: skipped}
	seen := map[int64]bool{}
	selections := make([][]core.RefetchClassLine, len(kept))
	for i, entry := range kept {
		lines, err := native.db.SourceClassLines(ctx, entry.account.Provider, accountIDOf(native, entry.account))
		if err != nil {
			return refetchClassReport{}, err
		}
		fresh := make([]core.RefetchClassLine, 0, len(lines))
		for _, line := range lines {
			if !seen[line.ID] {
				fresh = append(fresh, line)
			}
		}
		chosen := core.SelectRefetchClasses(fresh, since, limit)
		for _, line := range chosen {
			seen[line.ID] = true
		}
		selections[i] = chosen
		report.selected += len(chosen)
	}
	if apply && report.selected > 0 {
		result, err := native.db.Backup(ctx, "", native.now, core.BackupKeepCount(0))
		if err != nil {
			return refetchClassReport{}, err
		}
		report.backup = &result.Path
	}
	for i, entry := range kept {
		tally, err := refetchClassWalk(ctx, native, entry, selections[i], apply)
		if err != nil {
			return refetchClassReport{}, err
		}
		report.perAccount = append(report.perAccount, refetchClassAccountReport{
			slug: entry.account.Slug, provider: entry.account.Provider, selected: len(selections[i]),
			tally: tally, remaining: core.RefetchRemaining(len(selections[i]), classTallySeen(tally))})
		report.filled += tally.Filled
		report.byClass[core.SourceClassPrimary] += tally.ByClass[core.SourceClassPrimary]
		report.byClass[core.SourceClassOther] += tally.ByClass[core.SourceClassOther]
		report.noClass += tally.NoClass
		report.missing += tally.Missing
		report.errors += tally.Errors
		report.remaining += core.RefetchRemaining(len(selections[i]), classTallySeen(tally))
	}
	messageKey := "msg.services_mail.source_class_dry_run" //nolint:misspell // message key
	if apply {
		messageKey = "msg.services_mail.source_class_applied" //nolint:misspell // message key
	}
	report.message = tr.T(messageKey, core.IntParam("n", int64(report.filled))) //nolint:misspell // param name
	return report, nil
}

func classTallySeen(tally core.RefetchClassTally) int {
	return tally.Filled + tally.NoClass + tally.Missing + tally.Errors
}

// nil when the account is not in the database.
func accountIDOf(native nativeRead, account core.Compte) *int64 {
	id, err := native.db.AccountIDBySlug(context.Background(), account.Slug)
	if err != nil {
		return nil //nolint:nilerr // without the row the account's historical channels are read all the same
	}
	return id
}

// A batch reaches the database only under --apply.
func refetchClassWalk(ctx context.Context, native nativeRead, entry refetchClassKept,
	chosen []core.RefetchClassLine, apply bool) (core.RefetchClassTally, error) {
	var walkErr error
	tally := core.WalkRefetchClasses(chosen,
		func(ref string) (string, error) { return entry.conn.ReadSourceClass(ctx, ref) },
		func(batch []core.RefetchClassBatch) {
			if !apply || len(batch) == 0 || walkErr != nil {
				return
			}
			if err := native.db.WriteSourceClasses(ctx, batch); err != nil {
				walkErr = err
			}
		}, time.Sleep)
	return tally, walkErr
}

func refetchClassValue(report refetchClassReport) core.Value {
	perAccount := make([]core.Value, len(report.perAccount))
	for i, line := range report.perAccount {
		perAccount[i] = objectOf(
			fld("compte", core.StringValue(line.slug)), //nolint:misspell // internal key, translated at the boundary
			fld("connecteur", core.StringValue(line.provider)),
			fld("selectionnes", core.IntValue(int64(line.selected))),       //nolint:misspell // internal key
			fld("remplis", core.IntValue(int64(line.tally.Filled))),        //nolint:misspell // internal key
			fld("par_classe", classCountsValue(line.tally.ByClass)),        //nolint:misspell // internal key
			fld("sans_classe", core.IntValue(int64(line.tally.NoClass))),   //nolint:misspell // internal key
			fld("introuvables", core.IntValue(int64(line.tally.Missing))),  //nolint:misspell // internal key
			fld("ids_introuvables", int64ListValue(line.tally.MissingIDs)), //nolint:misspell // internal key
			fld("erreurs", core.IntValue(int64(line.tally.Errors))),
			fld("echecs", refetchFailuresValue(line.tally.Failures)), //nolint:misspell // internal key
			fld("arret", nullableStopValue(line.tally.Stop)),         //nolint:misspell // internal key
			fld("reste", core.IntValue(int64(line.remaining))),       //nolint:misspell // internal key
		)
	}
	var backup = core.NullValue()
	if report.backup != nil {
		backup = core.StringValue(*report.backup)
	}
	skipped := make([]core.Value, len(report.skipped))
	for i, line := range report.skipped {
		skipped[i] = objectOf(
			fld("compte", core.StringValue(line.slug)), //nolint:misspell // internal key, translated at the boundary
			fld("connecteur", core.StringValue(line.provider)),
			fld("raison", core.StringValue(line.reason)), //nolint:misspell // internal key
		)
	}
	return objectOf(
		fld("a_sec", core.BoolValue(report.dryRun)),                //nolint:misspell // internal key, translated at the boundary
		fld("sauvegarde", backup),                                  //nolint:misspell // internal key
		fld("selectionnes", core.IntValue(int64(report.selected))), //nolint:misspell // internal key
		fld("remplis", core.IntValue(int64(report.filled))),        //nolint:misspell // internal key
		fld("par_classe", classCountsValue(report.byClass)),        //nolint:misspell // internal key
		fld("sans_classe", core.IntValue(int64(report.noClass))),   //nolint:misspell // internal key
		fld("introuvables", core.IntValue(int64(report.missing))),  //nolint:misspell // internal key
		fld("erreurs", core.IntValue(int64(report.errors))),
		fld("reste", core.IntValue(int64(report.remaining))), //nolint:misspell // internal key
		fld("par_compte", core.ListValue(perAccount)),        //nolint:misspell // internal key
		fld("skipped", core.ListValue(skipped)),
		fld("message", core.StringValue(report.message)), //nolint:misspell // internal key
	)
}

func classCountsValue(byClass map[string]int) core.Value {
	return objectOf(
		fld(core.SourceClassPrimary, core.IntValue(int64(byClass[core.SourceClassPrimary]))),
		fld(core.SourceClassOther, core.IntValue(int64(byClass[core.SourceClassOther]))),
	)
}

// A null status: the call got no answer.
func refetchFailuresValue(failures []core.RefetchFailure) core.Value {
	values := make([]core.Value, len(failures))
	for i, failure := range failures {
		status := core.NullValue()
		if failure.Status != 0 {
			status = core.IntValue(int64(failure.Status))
		}
		values[i] = objectOf(fld("id", core.IntValue(failure.ID)), fld("statut", status)) //nolint:misspell // internal key
	}
	return core.ListValue(values)
}

// null when the pass ran to its end.
func nullableStopValue(stop string) core.Value {
	if stop == "" {
		return core.NullValue()
	}
	return core.StringValue(stop)
}
