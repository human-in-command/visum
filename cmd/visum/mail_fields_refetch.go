// dry run by default: --apply backs the database up first, then writes only typed rows, address rows and gone marks

package main

import (
	"context"
	"io"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type mailFieldsPlan struct {
	account core.Compte
	chosen  []core.RefetchMailLine
	conn    core.ConnectorRead
}

type mailFieldsAccountReport struct {
	slug      string
	provider  string
	selected  int
	tally     core.RefetchMailTally
	remaining int
}

type mailFieldsCountReport struct {
	selected   int
	sealed     int
	perAccount []mailFieldsPlan
	message    string
}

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

// --budget-seconds is read as whole seconds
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
	if v.flag("compter") && v.flag("appliquer") { //nolint:misspell // internal dest names
		reason := native.rt.tr.T("msg.services_mail.mail_fields_count_apply")
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	accounts, code, done := refetchClassAccounts(native, v, internal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	if v.flag("compter") { //nolint:misspell // internal dest name
		count, err := runRefetchMailFieldsCount(ctx, native, accounts, since, limit)
		if err != nil {
			return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
		}
		return succeed(native, internal, mailFieldsCountValue(count), nil, wantJSON, stdout, stderr)
	}
	report, err := runRefetchMailFields(ctx, native, accounts, since, limit, budget, v.flag("appliquer")) //nolint:misspell // internal dest name
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, mailFieldsReportValue(report), nil, wantJSON, stdout, stderr)
}

// no --budget-seconds is no budget; the second answer says a refusal was already written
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

// only an account holding a chosen mail is opened (a messaging account without e-mail is never touched)
// one backup under --apply, before any write; the budget is shared by the whole run
func selectRefetchMailFields(ctx context.Context, native nativeRead, accounts []core.Compte,
	since string, limit int) ([]mailFieldsPlan, int, error) {
	seen := map[int64]bool{}
	var plans []mailFieldsPlan
	sealed := 0
	for _, account := range accounts {
		lines, accountSealed, err := native.db.MailFieldLines(ctx, account.Provider, accountIDOf(native, account))
		if err != nil {
			return nil, 0, err
		}
		sealed += accountSealed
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
		plans = append(plans, mailFieldsPlan{account: account, chosen: chosen})
	}
	return plans, sealed, nil
}

func runRefetchMailFieldsCount(ctx context.Context, native nativeRead, accounts []core.Compte,
	since string, limit int) (mailFieldsCountReport, error) {
	plans, sealed, err := selectRefetchMailFields(ctx, native, accounts, since, limit)
	if err != nil {
		return mailFieldsCountReport{}, err
	}
	report := mailFieldsCountReport{sealed: sealed, perAccount: plans}
	for _, plan := range plans {
		report.selected += len(plan.chosen)
	}
	report.message = native.rt.tr.T("msg.services_mail.mail_fields_count", core.IntParam("n", int64(report.selected))) //nolint:misspell // param name
	return report, nil
}

func mailFieldsCountValue(report mailFieldsCountReport) core.Value {
	perAccount := make([]core.Value, len(report.perAccount))
	for i, plan := range report.perAccount {
		perAccount[i] = objectOf(
			fld("compte", core.StringValue(plan.account.Slug)), //nolint:misspell // internal key, translated at the boundary
			fld("connecteur", core.StringValue(plan.account.Provider)),
			fld("selectionnes", core.IntValue(int64(len(plan.chosen)))), //nolint:misspell // internal key
		)
	}
	return objectOf(
		fld("count_only", core.BoolValue(true)),
		fld("selectionnes", core.IntValue(int64(report.selected))), //nolint:misspell // internal key
		fld("scellees", core.IntValue(int64(report.sealed))),
		fld("par_compte", core.ListValue(perAccount)),    //nolint:misspell // internal key
		fld("message", core.StringValue(report.message)), //nolint:misspell // internal key
	)
}

func runRefetchMailFields(ctx context.Context, native nativeRead, accounts []core.Compte,
	since string, limit int, budget time.Duration, apply bool) (mailFieldsReport, error) {
	report := mailFieldsReport{dryRun: !apply}
	plans, sealed, err := selectRefetchMailFields(ctx, native, accounts, since, limit)
	if err != nil {
		return mailFieldsReport{}, err
	}
	report.sealed = sealed
	for _, plan := range plans {
		report.selected += len(plan.chosen)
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

// a write error is kept and returned once the pass has run down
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

func mailFieldsOptions() []optDecl {
	options := refetchOptions("arg.message relire-champs-mail", true)
	budget := optDecl{flag: "--budget-seconds", dest: "budget", kind: optInt, help: "arg.message relire-champs-mail.budget", metavar: "SECONDS"} //nolint:misspell // internal dest name
	count := optDecl{flag: "--count", dest: "compter", kind: optFlag, help: "arg.message relire-champs-mail.compter"}                            //nolint:misspell // internal dest name
	// The budget stands before --apply, which closes the list.
	return slices.Insert(options, len(options)-1, budget, count)
}
