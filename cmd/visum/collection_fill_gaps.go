package main

import (
	"context"
	"io"
	"strconv"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/notifier"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type gapFillTarget struct {
	provider string
	account  core.Compte
}

// passed: the accounts with a good pass in this run; nil counts every account (a fill asked by hand)
type gapFillSetup struct {
	native  nativeRead
	reg     *connectors.Registry
	env     connectors.Environment
	targets []gapFillTarget
	synced  store.SpaceSyncResult
	spaces  core.SpaceAccounts
	bySlug  map[string]core.Espace
	window  core.SlotWindow
	passed  map[string]bool
}

type gapFillConn struct {
	source    string
	conn      core.ConnectorRead
	abilities core.HistoryAbilities
	account   core.Compte
	accountID int64
	spaceID   int64
}

type gapFillContext struct {
	setup  gapFillSetup
	conns  map[string]gapFillConn
	read   map[string]core.GapReaders
	passed map[core.GapSource]bool
}

// a target that cannot be opened reads nothing back in this run
func (s gapFillSetup) build(ctx context.Context) *gapFillContext {
	fc := &gapFillContext{setup: s, conns: map[string]gapFillConn{}, read: map[string]core.GapReaders{},
		passed: map[core.GapSource]bool{}}
	for _, target := range s.targets {
		account := target.account
		conn, err := openConnector(s.native.db, s.reg, target.provider, &account, s.env)
		if err != nil {
			continue
		}
		abilities := core.HistoryAbilities{Bound: boundAbilityOf(conn)}
		if chats, ok := conn.(core.ConnectorHistoryChats); ok {
			abilities.Chats = chats
		}
		if window, ok := conn.(core.ConnectorHistoryWindow); ok {
			abilities.Window = window
		}
		abilities = historyWithin(s.native.conf, target.provider, abilities)
		source := conn.Capabilities().Source
		synced := s.synced.Accounts[account.Slug]
		fc.conns[account.Slug] = gapFillConn{source: source, conn: conn, abilities: abilities, account: account,
			accountID: synced.AccountID, spaceID: synced.SpaceID}
		readers := fc.read[source]
		readers.Chats = readers.Chats || abilities.Chats != nil
		readers.Folders = readers.Folders || abilities.Window != nil
		fc.read[source] = readers
		if s.passed == nil || s.passed[account.Slug] {
			fc.passed[core.GapSource{Connector: source, Account: account.Slug}] = true
		}
	}
	return fc
}

func (fc *gapFillContext) run(now string, dryRun bool, budgetSec int) store.GapFillsRun {
	return store.GapFillsRun{Now: now, Read: fc.read, Passed: fc.passed, BudgetSec: budgetSec, DryRun: dryRun,
		Resolve: fc.resolve}
}

// false: no connector for the account now, or not the connector that recorded the gap
func (fc *gapFillContext) resolve(ctx context.Context, gap core.RecordedGap) (store.GapFillRun, bool) {
	conn, ok := fc.conns[gap.Account]
	if !ok || conn.source != gap.Connector {
		return store.GapFillRun{}, false
	}
	s := fc.setup
	native := s.native
	accountID, spaceID := conn.accountID, conn.spaceID
	owner := historyOwnerOrEmpty(ctx, conn.conn)
	cfg := store.HistoryConfig{
		System: conn.source, AccountID: &accountID, SpaceID: &spaceID, CursorAccountID: accountID,
		CursorScope: core.HistoryCursorScope(s.spaces.Accounts, conn.account.Slug),
		Now:         nowISO(native), Monotonic: func() float64 { return float64(time.Now().UnixNano()) / 1e9 },
		Sleep: func(_ context.Context, pause time.Duration) error {
			time.Sleep(pause)
			return nil
		},
		OwnerAddresses: owner.Addresses, OwnerPhones: owner.Phones,
		DefaultCountryCode: native.conf.Opt("general", "default_country_code"),
		DefaultMark:        native.conf.Opt("general", core.KeyDefaultMark), //nolint:misspell // stored setting name shared with Python
		WriteJournal:       readWriteJournal(native), Location: native.rt.loc, Translator: native.rt.tr,
	}
	schedules, _ := core.ReadScheduleTable(native.conf)
	wake := store.PassWakeupOptions{
		Now: nowISO(native), Zone: native.rt.loc, Family: "reel", AccountID: &accountID,
		WindowStartHour: s.window.StartHour, WindowEndHour: s.window.EndHour, WindowWeekdaysOnly: s.window.WeekdaysOnly,
		SpacesBySlug: s.bySlug, Schedules: schedules, Translator: native.rt.tr,
		PassKind: core.PassKindComplete, PassLabel: core.PassLabel(conn.source, core.PassKindComplete),
	}
	return store.GapFillRun{History: cfg, Abilities: conn.abilities, Wake: wake,
		Location: native.rt.loc, Translator: native.rt.tr}, true
}

func gapFillEntry(fill core.GapFill, outcome string, out store.GapFillOutcome, loc *time.Location) core.OrderedObject {
	return core.NewOrderedObject(
		fld("id", core.IntValue(fill.Gap.ID)),
		fld("connector", core.StringValue(fill.Gap.Connector)),
		fld("account", core.StringValue(fill.Gap.Account)),
		fld("channel", core.StringValue(fill.Gap.Channel)),
		fld("from", localTextValue(textOrNil(fill.From), loc)),
		fld("to", localTextValue(textOrNil(fill.To), loc)),
		fld("assumed_start", core.BoolValue(fill.AssumedStart)),
		fld("outcome", core.StringValue(outcome)),
		fld("reason", textOrNullValue(out.Reason)),
		fld("read", core.IntValue(int64(out.Report.Messages.Read))),
		fld("inserted", core.IntValue(int64(out.Report.Messages.Inserted))),
		fld("wake_ups", core.IntValue(int64(len(out.Wakeups)))),
		fld("unreadable", core.IntValue(int64(out.Report.Messages.Unreadable))),
		fld("write_errors", stringsValue(out.Report.WriteErrors)),
	)
}

func textOrNullValue(text string) core.Value {
	if text == "" {
		return core.NullValue()
	}
	return core.StringValue(text)
}

// nil when no notifier can be built
func notifierOf(native nativeRead, warn func(string)) core.WakeupNotifier {
	wake, err := notifier.New(native.conf, notifier.Options{Translator: native.rt.tr,
		Notes: notesWriter{native: native, warn: warn}, Host: wakeHost(native)})
	if err != nil {
		warn(err.Error())
		wake = nil // the keys that have a wake command of their own are woken all the same
	}
	all, err := withKeyChannels(context.Background(), native, wake)
	if err != nil {
		warn(err.Error())
		return wake
	}
	return all
}

func gapLeftOutEntry(left core.GapLeftOut, loc *time.Location) core.OrderedObject {
	gap := left.Gap
	return core.NewOrderedObject(
		fld("id", core.IntValue(gap.ID)),
		fld("connector", core.StringValue(gap.Connector)),
		fld("account", core.StringValue(gap.Account)),
		fld("channel", core.StringValue(gap.Channel)),
		fld("from", localTextValue(textOrNil(gap.From), loc)),
		fld("to", localTextValue(textOrNil(gap.To), loc)),
		fld("assumed_start", core.BoolValue(false)),
		fld("outcome", core.StringValue(left.Reason)),
		fld("reason", core.NullValue()),
		fld("read", core.IntValue(0)),
		fld("inserted", core.IntValue(0)),
		fld("wake_ups", core.IntValue(0)),
		fld("unreadable", core.IntValue(0)),
		fld("write_errors", stringsValue(nil)),
	)
}

func gapFillOutcomeName(out store.GapFillOutcome) string {
	switch {
	case out.Filled:
		return "filled"
	case out.Failed:
		return "failed"
	case out.Cut && out.Reason == "busy":
		return "busy"
	case out.Cut:
		return "cut"
	case out.Reason != "":
		return out.Reason
	}
	return "unknown"
}

const gapNotRun = "not_run"

// outcomes match the fills in order (store.RunGapFills)
func gapFillsValue(plan core.GapFillPlan, outcomes []store.GapFillOutcome, dryRun, failed bool, loc *time.Location) core.Value {
	items := make([]core.Value, 0, len(plan.Fills)+len(plan.LeftOut))
	busy := len(outcomes) > 0 && outcomes[len(outcomes)-1].Reason == "busy"
	for i, fill := range plan.Fills {
		var out store.GapFillOutcome
		outcome := "planned"
		switch {
		case dryRun:
		case i < len(outcomes):
			out = outcomes[i]
			outcome = gapFillOutcomeName(out)
		case busy:
			outcome = "busy"
		case failed:
			outcome = gapNotRun
		default:
			outcome = core.GapSkipBudget
		}
		items = append(items, core.ObjectValue(gapFillEntry(fill, outcome, out, loc)))
	}
	for _, left := range plan.LeftOut {
		items = append(items, core.ObjectValue(gapLeftOutEntry(left, loc)))
	}
	return core.ListValue(items)
}

// the wake-up signals go out after the fills are committed, as in a pass
func deliverGapSignals(ctx context.Context, db *store.DB, notify core.WakeupNotifier, native nativeRead,
	outcomes []store.GapFillOutcome) []string {
	var warnings []string
	for _, out := range outcomes {
		if len(out.PendingSignals) == 0 {
			continue
		}
		if notify == nil {
			warnings = append(warnings, native.rt.tr.T("msg.gap_fill.signal_undelivered"))
			continue
		}
		if _, err := db.SignalWakeups(ctx, notify, out.PendingSignals, native.rt.tr, func() string { return nowISO(native) }); err != nil {
			warnings = append(warnings, err.Error())
		}
	}
	return warnings
}

// a gap closed without a mail read is a doubt: told, not only listed
func gapReservationWarnings(fill core.GapFill, out store.GapFillOutcome, native nativeRead) []string {
	if !out.Filled || out.Reason != core.GapFillNothingRead {
		return nil
	}
	return []string{native.rt.tr.T("msg.gap_fill.nothing_read", core.IntParam("id", fill.Gap.ID),
		core.StringParam("channel", fill.Gap.Channel))}
}

// an error of the run is a warning: the fills made are still listed and signalled, after their commit
func gapFillsRun(ctx context.Context, db *store.DB, fc *gapFillContext, notify core.WakeupNotifier,
	dryRun bool, budgetSec int) (core.Value, []string) {
	native := fc.setup.native
	plan, outcomes, err := db.RunGapFills(ctx, fc.run(nowISO(native), dryRun, budgetSec))
	var warnings []string
	if err != nil {
		warnings = append(warnings, err.Error())
	}
	warnings = append(warnings, deliverGapSignals(ctx, db, notify, native, outcomes)...)
	for i, out := range outcomes {
		if i < len(plan.Fills) {
			warnings = append(warnings, gapReservationWarnings(plan.Fills[i], out, native)...)
		}
	}
	return gapFillsValue(plan, outcomes, dryRun, err != nil, native.rt.loc), warnings
}

// a dry run writes nothing: existing ids are read, zero for an account with no row yet
func syncedOrStored(ctx context.Context, db *store.DB, spaces core.SpaceAccounts, dryRun bool) (store.SpaceSyncResult, error) {
	if !dryRun {
		return db.SyncSpaceAccounts(ctx, spaces)
	}
	out := store.SpaceSyncResult{Accounts: map[string]store.SyncedAccount{}}
	for _, account := range spaces.Accounts {
		accountID, spaceID, _, err := db.HistoryAccountIDs(ctx, account.Slug)
		if err != nil {
			return store.SpaceSyncResult{}, err
		}
		out.Accounts[account.Slug] = store.SyncedAccount{AccountID: accountID, SpaceID: spaceID}
	}
	return out, nil
}

func rowID(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

func (r *collectRun) gapFills(ctx context.Context) core.Value {
	c := r.call
	waiting, err := c.native.db.GapCandidates(ctx)
	if err != nil || len(waiting) == 0 {
		if err != nil {
			c.warnings = append(c.warnings, err.Error())
		}
		return core.ListValue(nil)
	}
	targets := make([]gapFillTarget, 0, len(r.plan.Targets))
	for _, target := range r.plan.Targets {
		targets = append(targets, gapFillTarget{provider: target.Account.Provider, account: target.Account})
	}
	fc := gapFillSetup{native: c.native, reg: c.registry, env: c.environment(), targets: targets, synced: c.synced,
		spaces: c.spaces, bySlug: c.bySlug, window: c.window, passed: r.passedAccounts()}.build(ctx)
	value, warnings := gapFillsRun(ctx, c.native.db, fc, r.notifier, c.dryRun, 0)
	c.warnings = append(c.warnings, warnings...)
	return value
}

// --gap runs one gap by hand, past the age limit and the give-up
func collectionFillGapsVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ctx := context.Background()
	tr := native.rt.tr
	spaces, err := core.ReadSpaces(native.conf)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	bySlug := map[string]core.Espace{}
	for _, space := range spaces.Spaces {
		bySlug[space.Slug] = space
	}
	start, end, weekdays, err := core.CollectionWindow(native.conf)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	trial, _, err := native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	reg, err := newConnectorRegistry(tr, trial == "1")
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	dryRun := v.flag("a_sec") //nolint:misspell // internal dest name
	synced, err := syncedOrStored(ctx, native.db, spaces, dryRun)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	accounts := core.FilterAccounts(spaces.Accounts, bySlug, core.AccountFilter{}, true)
	targets := make([]gapFillTarget, 0, len(accounts))
	for _, account := range accounts {
		targets = append(targets, gapFillTarget{provider: account.Provider, account: account})
	}
	fc := gapFillSetup{native: native, reg: reg, env: connectors.Environment{Config: native.conf, Clock: collectClock{},
		Translator: tr, Transport: processTransport()}, targets: targets, synced: synced, spaces: spaces, bySlug: bySlug,
		window: core.SlotWindow{StartHour: start, EndHour: end, WeekdaysOnly: weekdays}}.build(ctx)
	budget := 0
	if raw, ok := v.intValue("budget_sec"); ok {
		budget = int(raw)
	}
	var warnings []string
	warn := func(w string) { warnings = append(warnings, w) }
	notify := notifierOf(native, warn)
	if !v.has("gap") {
		value, runWarnings := gapFillsRun(ctx, native.db, fc, notify, dryRun, budget)
		return succeed(native, internal, fillGapsData(value), append(warnings, runWarnings...), wantJSON, stdout, stderr)
	}
	id, err := strconv.ParseInt(v.text("gap"), 10, 64)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	fill, out, lookup, err := native.db.FillGapByID(ctx, id, fc.run(nowISO(native), dryRun, budget))
	switch {
	case err != nil:
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	case lookup == store.GapNotFound:
		return failCode(native, internal, "introuvable", tr.T("msg.gap_fill.not_found", //nolint:misspell // internal error code
			core.IntParam("id", id)), wantJSON, stdout, stderr)
	case lookup == store.GapAlready:
		return failCode(native, internal, "conflit", tr.T("msg.gap_fill.already", //nolint:misspell // internal error code
			core.IntParam("id", id)), wantJSON, stdout, stderr)
	}
	outcome := gapFillOutcomeName(out)
	if dryRun && out.Reason == "" {
		outcome = "planned"
	}
	warnings = append(warnings, deliverGapSignals(ctx, native.db, notify, native, []store.GapFillOutcome{out})...)
	warnings = append(warnings, gapReservationWarnings(fill, out, native)...)
	entry := core.ListValue([]core.Value{core.ObjectValue(gapFillEntry(fill, outcome, out, native.rt.loc))})
	return succeed(native, internal, fillGapsData(entry), warnings, wantJSON, stdout, stderr)
}

func fillGapsData(list core.Value) core.Value {
	return core.ObjectValue(core.NewOrderedObject(fld("gap_fills", list)))
}
