// The native `visum collect` command (from `cmd_collecter` in `services_collecte.py`): one collection pass over the
// accounts the filters name. This file decides: which accounts, which route, whether Python answers instead, and the
// order of the refusals. Running one account is collect_account.go, the report is collect_report.go.
//
// The hand-over to Python is decided before anything is written, locked or printed: a call is never half native,
// half Python.
package main

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/notifier"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// collectDecl declares `collect [--teams] [--shadow] [--dry-run] [--force] [--no-conversation]` and its account filters.
func collectDecl() verbDecl {
	return verbDecl{
		internal: "collecter", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--teams", dest: "teams", kind: optFlag},
			{flag: "--shadow", dest: "ombre", kind: optFlag},                                                     //nolint:misspell // internal dest name
			{flag: "--dry-run", dest: "a_sec", kind: optFlag},                                                    //nolint:misspell // internal dest name
			{flag: "--force", dest: "force", kind: optFlag},                                                      //nolint:misspell // internal dest name
			{flag: "--no-conversation", dest: "sans_conversation", kind: optFlag},                                //nolint:misspell // internal dest name
			{flag: "--space", dest: "espace", kind: optText},                                                     //nolint:misspell // internal dest name
			{flag: "--category", dest: "categorie", kind: optChoice, choices: []string{"perso", "pro", "autre"}}, //nolint:misspell // internal dest name and stored category values, shared with Python
			{flag: "--account", dest: "compte", kind: optText},                                                   //nolint:misspell // internal dest name
			{flag: "--tool", dest: "outil", kind: optText},                                                       //nolint:misspell // internal dest name
			{flag: "--connector", dest: "connecteur", kind: optText},                                             //nolint:misspell // internal dest name
		}},
		native: collectVerb,
	}
}

// runCollect answers `collect` natively, or hands the whole line to Python.
func runCollect(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runBare(argv, req, prog0, stdout, stderr, collectDecl())
}

// collectCall is everything one call reads and decides, in the order it needs it.
type collectCall struct {
	native   nativeRead
	v        *leafValues
	internal string
	wantJSON bool
	stdout   io.Writer
	stderr   io.Writer
	registry *connectors.Registry
	teams    bool
	force    bool
	dryRun   bool
	window   core.SlotWindow
	spaces   core.SpaceAccounts
	bySlug   map[string]core.Espace
	synced   store.SpaceSyncResult
	warnings []string
}

// notNativeStatistics are the connectors whose pass statistics Python reports and Go does not count yet: their
// calls stay with Python rather than answer a report that differs.
var notNativeStatistics = map[string]bool{"imap": true, "sms_gateway": true}

// collectVerb answers `collect` (`cmd_collecter`).
func collectVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	call := &collectCall{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr,
		teams: v.flag("teams"), force: v.flag("force"), dryRun: v.flag("a_sec")} //nolint:misspell // internal dest name
	ctx := context.Background()
	if code, done := call.prepare(ctx); done {
		return code
	}
	plan, code, done := call.plan(ctx)
	if done {
		return code
	}
	return call.execute(ctx, plan)
}

// prepare reads the configuration and decides the hand-over, before any write.
func (c *collectCall) prepare(ctx context.Context) (int, bool) {
	spaces, err := core.ReadSpaces(c.native.conf)
	if err != nil {
		return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	c.spaces = spaces
	c.bySlug = map[string]core.Espace{}
	for _, space := range spaces.Spaces {
		c.bySlug[space.Slug] = space
	}
	start, end, weekdays, err := core.CollectionWindow(c.native.conf)
	if err != nil {
		return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	c.window = core.SlotWindow{StartHour: start, EndHour: end, WeekdaysOnly: weekdays,
		RawStart: strings.TrimSpace(c.native.conf.Opt(core.CollectSection, "heure_debut")),
		RawEnd:   strings.TrimSpace(c.native.conf.Opt(core.CollectSection, "heure_fin"))}
	if c.window.RawStart == "" {
		c.window.RawStart = "8"
	}
	if c.window.RawEnd == "" {
		c.window.RawEnd = "20"
	}
	trial, _, err := c.native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	c.registry, err = newConnectorRegistry(c.native.rt.tr, trial == "1")
	if err != nil {
		return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	if code, _ := core.CollectHandover(c.handoverInput()); code != "" {
		return handToPython(c.native, c.v, c.stdout, c.stderr), true
	}
	return 0, false
}

// handoverInput is what the hand-over decision reads: the configuration only.
func (c *collectCall) handoverInput() core.CollectHandoverInput {
	ported := map[string]bool{}
	for _, name := range c.registry.Names() {
		ported[name] = !notNativeStatistics[name]
	}
	mode, _ := c.notificationMode()
	return core.CollectHandoverInput{
		Accounts:       c.filteredAccounts(),
		NativeProvider: func(provider string) bool { return ported[provider] },
		NotifierNeeded: core.CollectNeedsNotifier(c.passMode(), c.dryRun),
		NotifyMode:     mode,
		NotesNative:    false,
	}
}

// notificationMode is `[notification] mode`, "" when it is unknown (the error comes later, when a notifier is needed).
func (c *collectCall) notificationMode() (string, error) {
	return core.NotificationMode(c.native.conf.Opt("notification", "mode"), c.native.rt.tr)
}

// passMode is the mode of the call; the stored setting is read by the caller of the plan when it matters.
func (c *collectCall) passMode() string {
	stored, _, _ := c.native.db.Setting(context.Background(), "mode_collecte") //nolint:misspell // stored setting name shared with Python
	return core.CollectMode(c.v.flag("ombre"), stored)                         //nolint:misspell // internal dest name
}

// filteredAccounts are the active accounts the CLI filters keep, in file order.
func (c *collectCall) filteredAccounts() []core.Compte {
	filter := core.AccountFilter{Space: c.v.text("espace"), Category: c.v.text("categorie"),
		Account: c.v.text("compte"), Tool: c.v.text("outil"), Connector: c.v.text("connecteur")}
	return core.FilterAccounts(c.spaces.Accounts, c.bySlug, filter, true)
}

// plan syncs the spaces and accounts, then decides which accounts to visit; a call with nothing to do answers here.
func (c *collectCall) plan(ctx context.Context) (core.CollectPlan, int, bool) {
	synced, err := c.native.db.SyncSpaceAccounts(ctx, c.spaces)
	if err != nil {
		return core.CollectPlan{}, failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
	}
	c.synced = synced
	accounts := c.filteredAccounts()
	planned := make([]core.PlanAccount, 0, len(accounts))
	for _, account := range accounts {
		var space *core.Espace
		if known, ok := c.bySlug[account.Space]; ok {
			space = &known
		}
		planned = append(planned, core.PlanAccount{Account: account, Space: space,
			ReadsChats: !c.teams || c.readsChats(account)})
	}
	refs := core.ConfiguredNoteRefs(c.native.conf.Opt(core.CollectSection, "chats_notes"))
	plan := core.PlanCollection(core.CollectPlanInput{Accounts: planned, Teams: c.teams, Force: c.force,
		Now: c.native.now, Location: c.native.rt.loc, Window: c.window,
		NotesOffHours: core.BoolINI(c.native.conf.Opt(core.CollectSection, "notes_hors_creneau"), true), NoteRefs: refs})
	remaining := 0
	if !plan.Nothing() {
		remaining, err = c.native.db.BackoffRemaining(ctx, plan.Genre, nowISO(c.native))
		if err != nil {
			return plan, failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr), true
		}
		plan = core.CollectBackoffPlan(plan, c.force, remaining)
	}
	if plan.Nothing() {
		return plan, c.answerNothing(plan, remaining), true
	}
	return plan, 0, false
}

// readsChats says whether the connector of an account reads chats: only a connector that says no is left out; one that
// does not open stays in the pass, which says its error (`_sait_lire_chats`).
func (c *collectCall) readsChats(account core.Compte) bool {
	conn, err := openConnector(c.native.db, c.registry, account.Provider, &account, c.environment())
	if err != nil {
		return true
	}
	return conn.Capabilities().Chats
}

// environment is what an adapter is opened with; openConnector gives it the vault of its account.
func (c *collectCall) environment() connectors.Environment {
	return connectors.Environment{Config: c.native.conf, Clock: collectClock{},
		Translator: c.native.rt.tr}
}

// collectClock is the real clock of the adapters.
type collectClock struct{}

// Now is the current instant.
func (collectClock) Now() time.Time { return time.Now().UTC() }

// answerNothing is the `fait: false` answer of a call that has nothing to do.
func (c *collectCall) answerNothing(plan core.CollectPlan, remaining int) int {
	reason := plan.Reason(c.window, remaining, c.native.rt.tr)
	data := objectOf(fld("fait", core.BoolValue(false)), fld("raison", core.StringValue(reason))) //nolint:misspell // internal keys, translated at the boundary
	return succeed(c.native, c.internal, data, c.warnings, c.wantJSON, c.stdout, c.stderr)
}

// execute takes the lock, purges the old passes, runs every target and writes the report.
func (c *collectCall) execute(ctx context.Context, plan core.CollectPlan) int {
	mode := c.passMode()
	var wake core.WakeupNotifier
	if core.CollectNeedsNotifier(mode, c.dryRun) {
		var err error
		wake, err = notifier.New(c.native.conf, notifier.Options{Translator: c.native.rt.tr})
		if err != nil {
			return writeAppFailure(c.native, c.internal, err, c.wantJSON, c.stdout, c.stderr)
		}
	}
	lock, err := c.native.db.NewCollectionLock(ctx, plan.LockName)
	if err != nil {
		return failUsage(c.native, c.internal, err.Error(), c.wantJSON, c.stdout, c.stderr)
	}
	if !lock.Acquire() {
		busy := core.CollectPlan{NothingKey: core.CollectNothingBusy, Genre: plan.Genre}
		return c.answerNothing(busy, 0)
	}
	defer lock.Release()
	if !c.teams && !c.dryRun {
		if _, perr := c.native.db.PurgeOldPasses(ctx, nowISO(c.native)); perr != nil {
			c.warnings = append(c.warnings, c.native.rt.tr.T("msg.services_collecte.purge_failed",
				core.StringParam("erreur", perr.Error())))
		}
	}
	run := &collectRun{call: c, plan: plan, mode: mode, notifier: wake}
	return run.answer(ctx)
}
