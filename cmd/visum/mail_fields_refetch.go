// The native `message refetch-mail-fields` command (visum#816), on the model of `message refetch-source-class`
// (kept apart from mail_refetch.go, which is at its size limit). The stored mails that lack their typed fields
// (`message_mail`) are reread at the source, one at a time, paced, within an optional time budget. Dry run by
// default: nothing is written and no backup is taken. `--apply` backs the database up first, then writes only the
// typed rows, the address rows and the gone marks. A run cut by --limit or by the budget resumes from the database.

package main

import (
	"context"
	"io"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// mailFieldsPlan is one account the run reads: its configuration, the mails chosen in it, and, once opened, its
// connector. Only an account holding a chosen mail is opened.
type mailFieldsPlan struct {
	account core.Compte
	chosen  []core.RefetchMailLine
	conn    core.ConnectorRead
}

// mailFieldsAccountReport is one account's counts.
type mailFieldsAccountReport struct {
	slug      string
	provider  string
	selected  int
	tally     core.RefetchMailTally
	remaining int
}

// mailFieldsReport is the assembled answer of `message refetch-mail-fields`.
type mailFieldsReport struct {
	dryRun     bool
	backup     *string
	selected   int
	sealed     int
	filled     int
	gone       int
	refused    int
	remaining  int
	perAccount []mailFieldsAccountReport
	message    string
}

// messageRefetchMailFieldsVerb answers `message refetch-mail-fields` natively: every configured account (or the one
// --account names) is checked for its mails lacking typed fields, and only those holding one are read. The budget is
// read as whole seconds.
func messageRefetchMailFieldsVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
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
	budget, code, ok := mailFieldsBudget(native, v, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	accounts, code, done := refetchClassAccounts(native, v, internal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	report, err := runRefetchMailFields(ctx, native, accounts, since, limit, budget, v.flag("appliquer")) //nolint:misspell // internal dest name
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, mailFieldsReportValue(report), nil, wantJSON, stdout, stderr)
}

// mailFieldsBudget reads --budget-seconds: absent is no budget, below 1 is the reference's usage refusal. The
// second answer says the refusal was already written.
func mailFieldsBudget(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (time.Duration, int, bool) {
	if !v.has("budget") { //nolint:misspell // internal dest name
		return 0, 0, true
	}
	n, _ := v.intValue("budget") //nolint:misspell // internal dest name
	if n < 1 {
		reason := native.rt.tr.T("msg.services_mail.refetch_bad_budget") //nolint:misspell // message key
		return 0, failUsage(native, internal, reason, wantJSON, stdout, stderr), false
	}
	return time.Duration(n) * time.Second, 0, true
}

// runRefetchMailFields selects each account's mails first, so that only an account holding one is opened (a
// messaging account without e-mail is never touched). It then takes the backup once under --apply and walks each
// planned account: the reads, paced, the budget shared by the whole run, the writes only under --apply.
func runRefetchMailFields(ctx context.Context, native nativeRead, accounts []core.Compte,
	since string, limit int, budget time.Duration, apply bool) (mailFieldsReport, error) {
	report := mailFieldsReport{dryRun: !apply}
	seen := map[int64]bool{}
	var plans []mailFieldsPlan
	for _, account := range accounts {
		lines, sealed, err := native.db.MailFieldLines(ctx, account.Provider, accountIDOf(native, account))
		if err != nil {
			return mailFieldsReport{}, err
		}
		report.sealed += sealed
		fresh := make([]core.RefetchMailLine, 0, len(lines))
		for _, line := range lines {
			if !seen[line.ID] {
				fresh = append(fresh, line)
			}
		}
		chosen := core.SelectRefetchMailFields(fresh, since, limit)
		if len(chosen) == 0 {
			continue
		}
		for _, line := range chosen {
			seen[line.ID] = true
		}
		report.selected += len(chosen)
		plans = append(plans, mailFieldsPlan{account: account, chosen: chosen})
	}
	for i := range plans {
		conn, err := openTrialConnector(ctx, native, plans[i].account.Provider, &plans[i].account)
		if err != nil {
			return mailFieldsReport{}, err
		}
		plans[i].conn = conn
	}
	if apply && report.selected > 0 {
		result, err := native.db.Backup(ctx, "", native.now, core.BackupKeepCount(0))
		if err != nil {
			return mailFieldsReport{}, err
		}
		report.backup = &result.Path
	}
	var deadline time.Time
	if budget > 0 {
		deadline = time.Now().Add(budget)
	}
	expired := func() bool { return budget > 0 && time.Now().After(deadline) }
	for _, plan := range plans {
		tally, err := mailFieldsWalk(ctx, native, plan, apply, expired)
		if err != nil {
			return mailFieldsReport{}, err
		}
		seenHere := core.RefetchMailSeen(tally)
		remaining := core.RefetchRemaining(len(plan.chosen), seenHere)
		report.perAccount = append(report.perAccount, mailFieldsAccountReport{
			slug: plan.account.Slug, provider: plan.account.Provider, selected: len(plan.chosen),
			tally: tally, remaining: remaining})
		report.filled += tally.Filled
		report.gone += tally.Gone
		report.refused += tally.Refused
		report.remaining += remaining
	}
	messageKey := "msg.services_mail.mail_fields_dry_run" //nolint:misspell // message key
	if apply {
		messageKey = "msg.services_mail.mail_fields_applied" //nolint:misspell // message key
	}
	report.message = native.rt.tr.T(messageKey, core.IntParam("n", int64(report.filled))) //nolint:misspell // param name
	return report, nil
}

// mailFieldsWalk runs one account's pass: each chosen mail is reread once, paced; a written batch reaches the base
// only under --apply. A write error is kept and returned once the pass has run down.
func mailFieldsWalk(ctx context.Context, native nativeRead, plan mailFieldsPlan,
	apply bool, expired func() bool) (core.RefetchMailTally, error) {
	var writeErr error
	var tally core.RefetchMailTally
	read := func(ref string) (*core.SourceMailFacts, error) {
		msg, err := plan.conn.ReadMail(ctx, ref)
		if err != nil {
			return nil, err
		}
		return msg.MailFacts, nil
	}
	core.WalkRefetchMailFields(plan.chosen, read, &tally,
		func(batch []core.RefetchMailBatch) {
			if !apply || writeErr != nil {
				return
			}
			writeErr = native.db.WriteMailFields(ctx, batch)
		}, time.Sleep, expired)
	return tally, writeErr
}

// mailFieldsReportValue is the answer data of `message refetch-mail-fields`, with the internal keys of the reference
// (translated at the boundary by `succeed`).
func mailFieldsReportValue(report mailFieldsReport) core.Value {
	perAccount := make([]core.Value, len(report.perAccount))
	for i, line := range report.perAccount {
		perAccount[i] = objectOf(
			fld("compte", core.StringValue(line.slug)), //nolint:misspell // internal key, translated at the boundary
			fld("connecteur", core.StringValue(line.provider)),
			fld("selectionnes", core.IntValue(int64(line.selected))), //nolint:misspell // internal key
			fld("remplis", core.IntValue(int64(line.tally.Filled))),  //nolint:misspell // internal key
			fld("introuvables", core.IntValue(int64(line.tally.Gone))),
			fld("refusees", core.IntValue(int64(line.tally.Refused))),
			fld("echecs", refetchFailuresValue(line.tally.Failures)), //nolint:misspell // internal key
			fld("arret", nullableStopValue(line.tally.Stop)),         //nolint:misspell // internal key
			fld("reste", core.IntValue(int64(line.remaining))),       //nolint:misspell // internal key
		)
	}
	var backup = core.NullValue()
	if report.backup != nil {
		backup = core.StringValue(*report.backup)
	}
	return objectOf(
		fld("a_sec", core.BoolValue(report.dryRun)),                //nolint:misspell // internal key, translated at the boundary
		fld("sauvegarde", backup),                                  //nolint:misspell // internal key
		fld("selectionnes", core.IntValue(int64(report.selected))), //nolint:misspell // internal key
		fld("scellees", core.IntValue(int64(report.sealed))),
		fld("remplis", core.IntValue(int64(report.filled))),    //nolint:misspell // internal key
		fld("introuvables", core.IntValue(int64(report.gone))), //nolint:misspell // internal key
		fld("refusees", core.IntValue(int64(report.refused))),  //nolint:misspell // internal key
		fld("reste", core.IntValue(int64(report.remaining))),   //nolint:misspell // internal key
		fld("par_compte", core.ListValue(perAccount)),          //nolint:misspell // internal key
		fld("message", core.StringValue(report.message)),       //nolint:misspell // internal key
	)
}

// mailFieldsOptions are the options of `message refetch-mail-fields`: the backfill's shared ones and the budget.
func mailFieldsOptions() []optDecl {
	options := refetchOptions("arg.message relire-champs-mail", true)
	budget := optDecl{flag: "--budget-seconds", dest: "budget", kind: optInt, help: "arg.message relire-champs-mail.budget", metavar: "SECONDS"} //nolint:misspell // internal dest name
	// The budget stands before --apply, which closes the list.
	return slices.Insert(options, len(options)-1, budget)
}
