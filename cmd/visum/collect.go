// The hand-over to Python is decided before anything is written, locked or printed: a call is never half
// native, half Python.
package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/notifier"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

func collectDecl() verbDecl {
	return verbDecl{
		internal: "collecter", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--teams", alias: "--chats", dest: "teams", kind: optFlag, help: "arg.collecter.teams"},
			{flag: "--shadow", dest: "ombre", kind: optFlag, help: "arg.collecter.ombre"},                                               //nolint:misspell // internal dest name
			{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"},                                                      //nolint:misspell // internal dest name
			{flag: "--force", dest: "force", kind: optFlag, help: "arg.collect.force"},                                                  //nolint:misspell // internal dest name
			{flag: "--no-conversation", dest: "sans_conversation", kind: optFlag, help: "arg.sans-conversation"},                        //nolint:misspell // internal dest name
			{flag: "--space", dest: "espace", kind: optText, help: "arg.espace"},                                                        //nolint:misspell // internal dest name
			{flag: "--category", dest: "categorie", kind: optChoice, choices: []string{"perso", "pro", "autre"}, help: "arg.categorie"}, //nolint:misspell // internal dest name and stored category values, shared with Python
			{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},                                                      //nolint:misspell // internal dest name
			{flag: "--tool", dest: "outil", kind: optText, help: "arg.outil"},                                                           //nolint:misspell // internal dest name
			{flag: "--connector", dest: "connecteur", kind: optText, help: "arg.connecteur"},                                            //nolint:misspell // internal dest name
			{flag: "--quiet", dest: "silencieux", kind: optFlag, help: "arg.collecter.silencieux"},                                      //nolint:misspell // internal dest name
		}},
		native: collectVerb,
	}
}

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
	capture  *collectCapture
	quiet    bool

	chatsCovered bool
}

func collectVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	call := &collectCall{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr,
		teams: v.flag("teams"), force: v.flag("force"), dryRun: v.flag("a_sec"), //nolint:misspell // internal dest name
		quiet: v.flag("silencieux")} //nolint:misspell // internal dest name
	return call.runPass(context.Background())
}

func (c *collectCall) runPass(ctx context.Context) int {
	if code, done := c.prepare(ctx); done {
		return code
	}
	plan, code, done := c.plan(ctx)
	if done {
		return code
	}
	return c.execute(ctx, plan)
}

func (c *collectCall) prepare(ctx context.Context) (int, bool) {
	spaces, err := core.ReadSpaces(c.native.conf)
	if err != nil {
		return c.failUsage(err.Error()), true
	}
	c.spaces = spaces
	c.bySlug = map[string]core.Espace{}
	for _, space := range spaces.Spaces {
		c.bySlug[space.Slug] = space
	}
	start, end, weekdays, err := core.CollectionWindow(c.native.conf)
	if err != nil {
		return c.failUsage(err.Error()), true
	}
	c.window = core.SlotWindow{StartHour: start, EndHour: end, WeekdaysOnly: weekdays}
	trial, _, err := c.native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return c.failUsage(err.Error()), true
	}
	c.registry, err = newConnectorRegistry(c.native.rt.tr, trial == "1")
	if err != nil {
		return c.failUsage(err.Error()), true
	}
	if code, _ := core.CollectHandover(c.handoverInput()); code != "" {
		return c.handOver(), true
	}
	return 0, false
}

func (c *collectCall) handoverInput() core.CollectHandoverInput {
	ported := map[string]bool{}
	for _, name := range c.registry.Names() {
		ported[name] = true
	}
	mode, _ := c.notificationMode()
	_, notesNative, _ := resolveReactionSource(context.Background(), c.native)
	return core.CollectHandoverInput{
		Accounts:       c.filteredAccounts(),
		NativeProvider: func(provider string) bool { return ported[provider] },
		NotifierNeeded: core.CollectNeedsNotifier(c.passMode(), c.dryRun),
		NotifyMode:     mode,
		NotesNative:    notesNative,
	}
}

// "" when the mode is unknown: the error comes later, when a notifier is needed.
func (c *collectCall) notificationMode() (string, error) {
	return core.ConfiguredNotificationMode(c.native.conf, c.native.rt.tr)
}

func (c *collectCall) passMode() string {
	stored, _, _ := c.native.db.Setting(context.Background(), "mode_collecte") //nolint:misspell // stored setting name shared with Python
	return core.CollectMode(c.v.flag("ombre"), stored)                         //nolint:misspell // internal dest name
}

func (c *collectCall) filteredAccounts() []core.Compte {
	filter := core.AccountFilter{Space: c.v.text("espace"), Category: c.v.text("categorie"),
		Account: c.v.text("compte"), Tool: c.v.text("outil"), Connector: c.v.text("connecteur")}
	return core.FilterAccounts(c.spaces.Accounts, c.bySlug, filter, true)
}

func (c *collectCall) plan(ctx context.Context) (core.CollectPlan, int, bool) {
	synced, err := syncedOrStored(ctx, c.native.db, c.spaces, c.dryRun)
	if err != nil {
		return core.CollectPlan{}, c.failUsage(err.Error()), true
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
			ReadsChats: !c.teams || c.readsChats(account), ChatsOnly: core.ReadsOnlyChats(account.Provider)})
	}
	plan := core.PlanCollection(core.CollectPlanInput{Accounts: planned, Teams: c.teams})
	if code, done := c.sayUnread(ctx, plan); done {
		return plan, code, true
	}
	remaining := 0
	if !plan.Nothing() {
		remaining, err = c.native.db.BackoffRemaining(ctx, plan.Genre, nowISO(c.native))
		if err != nil {
			return plan, c.failUsage(err.Error()), true
		}
		plan = core.CollectBackoffPlan(plan, c.force, remaining)
	}
	if plan.Nothing() {
		return plan, c.answerNothing(plan, remaining), true
	}
	return plan, 0, false
}

func (c *collectCall) sayUnread(ctx context.Context, plan core.CollectPlan) (int, bool) {
	if len(plan.Unread) == 0 {
		return 0, false
	}
	var read map[string]bool
	if !c.chatsCovered {
		if c.v.text("compte") != "" { //nolint:misspell // internal dest name
			slug := plan.Unread[0]
			return c.refuse(&core.AppError{Code: core.CodeUnsupportedCapability, Reason: c.chatsOnlyLine(slug),
				Fix: "`" + c.native.rt.tr.Prog + " collect --teams --account " + slug + "`"}), true
		}
		read = c.warnNeverRead(ctx, plan.Unread)
	}
	if plan.Nothing() && !c.dryRun {
		if code, done := c.upkeep(ctx, plan); done {
			return code, done
		}
		if c.capture == nil && read != nil && plan.RefusesUnreadChatOnly(read) {
			tr := c.native.rt.tr
			return c.refuse(&core.AppError{Code: core.CodeUnsupportedCapability, Reason: plan.Reason(0, tr),
				Fix: "`" + tr.Prog + " collect --teams`"}), true
		}
	}
	return 0, false
}

func (c *collectCall) chatsOnlyLine(slug string) string {
	tr := c.native.rt.tr
	return tr.T("msg.services_collecte.chats_only_account",
		core.StringParam("prog", tr.Prog), core.StringParam("compte", slug)) //nolint:misspell // internal param name
}

func (c *collectCall) warnNeverRead(ctx context.Context, unread []string) map[string]bool {
	rows, err := c.native.db.HealthAccountRows(ctx)
	if err != nil {
		c.warnings = append(c.warnings, err.Error())
	}
	read := map[string]bool{}
	for _, row := range rows {
		read[row.Slug] = core.HasGoodChatPass(row.Provider, row.Streams)
	}
	for _, slug := range unread {
		if !read[slug] {
			c.warnings = append(c.warnings, c.chatsOnlyLine(slug))
		}
	}
	if err != nil {
		return nil
	}
	return read
}

func (c *collectCall) unreadEntry(account core.Compte) core.OrderedObject {
	return core.NewOrderedObject(fld("fait", core.BoolValue(false)), //nolint:misspell // internal key, translated at the boundary
		fld("raison", core.StringValue(c.chatsOnlyLine(account.Slug))), //nolint:misspell // internal key, translated at the boundary
		fld("espace", core.StringValue(account.Space)),                 //nolint:misspell // internal key, translated at the boundary
		fld("provider", core.StringValue(account.Provider)))
}

func (c *collectCall) upkeep(ctx context.Context, plan core.CollectPlan) (int, bool) {
	lock, held, code, done := c.lockPass(ctx, plan)
	if done || !held {
		return code, done
	}
	defer lock.Release()
	c.purgeOldPasses(ctx)
	clock := store.PassConfig{Now: func() string { return core.ToUTCISO(time.Now()) }}
	if _, err := c.indexer(clock)(ctx, true, float64(core.DefaultLoopMaxSeconds)); err != nil {
		c.warnings = append(c.warnings, err.Error())
	}
	return 0, false
}

func (c *collectCall) lockPass(ctx context.Context, plan core.CollectPlan) (*platform.FileLock, bool, int, bool) {
	lock, err := c.native.db.NewCollectionLock(ctx, plan.LockName)
	if err != nil {
		return nil, false, c.failUsage(err.Error()), true
	}
	held, err := lock.Acquire()
	if err != nil {
		return nil, false, c.appFailure(fmt.Errorf("take the collection lock: %w", err)), true
	}
	return lock, held, 0, false
}

func (c *collectCall) purgeOldPasses(ctx context.Context) {
	if _, err := c.native.db.PurgeOldPasses(ctx, nowISO(c.native)); err != nil {
		c.warnings = append(c.warnings, c.native.rt.tr.T("msg.services_collecte.purge_failed",
			core.StringParam("erreur", err.Error())))
	}
}

// Only a connector that says no is left out: one that does not open stays in the pass, which says its error.
func (c *collectCall) readsChats(account core.Compte) bool {
	if core.PartOff(c.native.conf, account.Provider, core.PartChat) {
		return false
	}
	conn, err := openConnector(c.native.db, c.registry, account.Provider, &account, c.environment())
	if err != nil {
		return true
	}
	return conn.Capabilities().Chats
}

func (c *collectCall) environment() connectors.Environment {
	return connectors.Environment{Config: c.native.conf, Clock: collectClock{},
		Translator: c.native.rt.tr, Transport: processTransport()}
}

type collectClock struct{}

func (collectClock) Now() time.Time { return time.Now().UTC() }

func (c *collectCall) answerNothing(plan core.CollectPlan, remaining int) int {
	reason := plan.Reason(remaining, c.native.rt.tr)
	data := objectOf(fld("fait", core.BoolValue(false)), fld("raison", core.StringValue(reason))) //nolint:misspell // internal keys, translated at the boundary
	if plan.NothingKey == core.CollectNothingChatsOnly && plan.SeveralAccounts() {
		run := &collectRun{call: c, plan: plan}
		many := run.runMany(context.Background())
		many.Object.Set("fait", core.BoolValue(false))      //nolint:misspell // internal key, translated at the boundary
		many.Object.Set("raison", core.StringValue(reason)) //nolint:misspell // internal key, translated at the boundary
		many.Object.Set("gap_fills", core.ListValue(nil))
		data = many
	}
	return c.succeed(data)
}

func (c *collectCall) execute(ctx context.Context, plan core.CollectPlan) int {
	mode := c.passMode()
	var wake core.WakeupNotifier
	if core.CollectNeedsNotifier(mode, c.dryRun) {
		var err error
		if core.NotesModeWithoutMicrosoft365(c.native.conf) {
			// The collection carries on: its wake-ups are kept, as with none, and the error is a warning.
			c.warnings = append(c.warnings, c.native.rt.tr.T("erreur.notification.mode_sans_microsoft365"))
		} else {
			notes := notesWriter{native: c.native, warn: func(w string) { c.warnings = append(c.warnings, w) }}
			wake, err = notifier.New(c.native.conf, notifier.Options{Translator: c.native.rt.tr, Notes: notes,
				Host: wakeHost(c.native)})
			if err != nil {
				return c.appFailure(err)
			}
		}
		if wake, err = withKeyChannels(ctx, c.native, wake); err != nil {
			return c.appFailure(err)
		}
	}
	lock, held, code, done := c.lockPass(ctx, plan)
	if done {
		return code
	}
	if !held {
		busy := core.CollectPlan{NothingKey: core.CollectNothingBusy, Genre: plan.Genre}
		return c.answerNothing(busy, 0)
	}
	defer lock.Release()
	if !c.teams && !c.dryRun {
		c.purgeOldPasses(ctx)
	}
	run := &collectRun{call: c, plan: plan, mode: mode, notifier: wake}
	return run.answer(ctx)
}
