// The native `visum health` command (#764): one read-only collection verdict per active account — the age of its last
// good pass against the freshness limit, its failed passes in a row, the state of its token or session — plus the state
// of the wake-up signal. Nothing is written and nothing leaves the machine, except with `--notify` (#765): then the
// check is the dead-man's switch and writes only the marks of its alerts (health_notify.go). The exit code is 4 when
// something is degraded, so a scheduler or a script can act on it without reading the answer. The same block heads
// `welcome` and `state`.
package main

import (
	"context"
	"io"
	"slices"

	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/core"
)

// exitHealthDegraded is the exit code of `health` when an account or the wake-up signal is degraded: the answer is
// still written in full, on stdout.
const exitHealthDegraded = 4

// healthBlockKey is the key of the collection health block in `welcome` and `state`.
const healthBlockKey = "collection_health"

// runHealth answers `health` natively.
func runHealth(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	const internal = "health"
	parsed := parseLeaf(argv[req.index+1:], before, leafSpec{allowNotify: true})
	if parsed.help {
		return writeHelp(argv, internal, stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer(internal), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if unrecognized := append(append([]string{}, parsed.unknown...), parsed.positionals...); len(unrecognized) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(unrecognized), stdout, stderr)
	}
	wantJSON := parsed.globals.json
	if parsed.notify {
		return runHealthNotify(prog0, argv, parsed.globals, wantJSON, stdout, stderr)
	}
	native, code, ok := openNativeRead(prog0, internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	report, err := collectHealthReport(context.Background(), native)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	value, err := healthWithGaps(report, native)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	code = succeed(native, internal, value, append(healthWarnings(native), levelWarnings(native)...), wantJSON, stdout, stderr)
	if code == exitOK && report.Degraded {
		return exitHealthDegraded
	}
	return code
}

// healthWarnings says what a verdict cannot judge: on a trial database (`visum demo`) there is no account to collect,
// and its demo account is not judged, so the answer says so rather than reading as a working collection.
func healthWarnings(native nativeRead) []string {
	trial, _, err := native.db.Setting(context.Background(), demoMarkerKey)
	if err != nil || trial != "1" {
		return nil
	}
	return []string{native.rt.tr.T("msg.health.trial_no_account")}
}

// collectHealthReport reads the passes, the vault (offline) and the clock, and decides the verdict of every active account.
func collectHealthReport(ctx context.Context, native nativeRead) (core.HealthReport, error) {
	rows, err := native.db.HealthAccountRows(ctx)
	if err != nil {
		return core.HealthReport{}, err
	}
	refused, err := native.db.WakeupSignalRefused(ctx)
	if err != nil {
		return core.HealthReport{}, err
	}
	vaultOf := vaultAccountsBySlug(native.conf)
	threshold := freshnessThreshold(native.conf)
	accounts := make([]core.AccountHealth, len(rows))
	for i, row := range rows {
		// A configuration that cannot be read judges the account as one without levels: the alert of a collection
		// that stopped on it must still be told.
		parts, perr := core.ProviderParts(native.conf, row.Provider)
		if perr != nil {
			parts = core.AccountParts{}
		}
		in := core.HealthAccountInput{Account: row.Slug, Provider: row.Provider, Streams: row.Streams, Parts: parts}
		if state, serr := native.db.ConnectionState(ctx, row.Provider, vaultOf[row.Slug],
			native.conf.Opt("general", "default_country_code"), nil, native.now, native.rt.tr, native.rt.loc); serr == nil {
			valid := state.Valid
			in.TokenValid = &valid
			if row.Provider == "imap" {
				set := slices.Contains(state.Settings, imap.AuthServIDSetting)
				in.AuthServIDSet = &set
			}
		}
		accounts[i] = core.EvaluateAccountHealth(in, native.now, threshold)
	}
	return core.BuildHealthReport(accounts, refused), nil
}

// vaultAccountsBySlug maps each configured account to the key of its credentials in the vault.
func vaultAccountsBySlug(conf *core.INIFile) map[string]string {
	out := map[string]string{}
	spaces, err := core.ReadSpaces(conf)
	if err != nil {
		return out
	}
	for i := range spaces.Accounts {
		out[spaces.Accounts[i].Slug] = core.VaultAccountSlug(&spaces.Accounts[i])
	}
	return out
}

// healthReportValue is the verdict of every account, newest facts first in each.
func healthReportValue(report core.HealthReport, native nativeRead) core.Value {
	accounts := make([]core.Value, len(report.Accounts))
	for i, a := range report.Accounts {
		var lastGood *string
		if a.LastGoodAt != "" {
			lastGood = &a.LastGoodAt
		}
		age := core.NullValue()
		if a.AgeMinutes != nil {
			age = core.IntValue(*a.AgeMinutes)
		}
		authServIDSet := core.NullValue()
		if a.AuthServIDSet != nil {
			authServIDSet = core.BoolValue(*a.AuthServIDSet)
		}
		accounts[i] = objectOf(
			fld("account", core.StringValue(a.Account)),
			fld("connector", core.StringValue(a.Provider)),
			fld("status", core.StringValue(a.Status)),
			fld("reasons", stringListValue(a.Reasons)),
			fld("last_good_pass", localTextValue(lastGood, native.rt.loc)),
			fld("age_minutes", age),
			fld("failures_in_a_row", core.IntValue(a.ConsecutiveFailures)),
			fld("error_code", nullableTextValue(nonEmptyPtr(a.ErrorCode))),
			fld("token", core.StringValue(a.Token)),
			fld("authserv_id_set", authServIDSet),
			fld("fix", nullableTextValue(nonEmptyPtr(a.Fix))),
		)
	}
	return objectOf(
		fld("degraded", core.BoolValue(report.Degraded)),
		fld("stale_after_minutes", core.IntValue(int64(freshnessThreshold(native.conf)))),
		fld("wakeup_signal_refused", core.BoolValue(report.SignalRefused)),
		fld("accounts", core.ListValue(accounts)),
	)
}

// healthWithGaps is the answer of `health`: the verdict of every account, and the gaps that wait. A gap does not
// degrade the collection, which works, but `ok` alone would hide it. `welcome` lists them on its own.
func healthWithGaps(report core.HealthReport, native nativeRead) (core.Value, error) {
	out := healthReportValue(report, native)
	gaps, err := native.db.RecentCollectionGaps(context.Background(), native.now)
	if err != nil {
		return out, err
	}
	return withCollectionGaps(out, core.GapsOfReadParts(native.conf, gaps), native.rt.loc, nowISO(native)), nil
}

// withHealthBlock lays the collection health block on the data of `welcome` or `state`. A block that cannot be read
// is a warning, never a failure of the command it heads.
func withHealthBlock(data core.Value, native nativeRead, warnings *[]string) core.Value {
	report, err := collectHealthReport(context.Background(), native)
	if err != nil {
		*warnings = append(*warnings, err.Error())
		return data
	}
	if data.Kind == core.ValueObject {
		data.Object.Set(healthBlockKey, healthReportValue(report, native))
	}
	return data
}

// healthCommandDecl declares the option `runHealth` reads through parseLeaf.
func healthCommandDecl() commandDecl {
	return commandDecl{options: []optDecl{{flag: "--notify", dest: "notify", kind: optFlag, help: "arg.notify"}}}
}
