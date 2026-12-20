// The native `collection seed` command (from `cmd_amorcer` of `assistant/services_collecte.py`): the initial
// pass that stores what the sources already hold as closed items, over every account the filters keep — real
// mode, no conversation loop, no wake-up. The hand-over to Python is decided before anything is written,
// locked or printed, like `collect`: a call is never half native, half Python.
package main

import (
	"context"
	"io"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// seedCall is everything one `collection seed` call reads and decides, in the order it needs it.
type seedCall struct {
	native   nativeRead
	v        *leafValues
	internal string
	wantJSON bool
	stdout   io.Writer
	stderr   io.Writer
	registry *connectors.Registry
	spaces   core.SpaceAccounts
	bySlug   map[string]core.Espace
	synced   store.SpaceSyncResult
	warnings []string
	dryRun   bool
}

// collectionSeedVerb answers `collection seed` (`cmd_amorcer`).
func collectionSeedVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	call := &seedCall{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr,
		dryRun: v.flag("a_sec")} //nolint:misspell // internal dest name
	return call.run(context.Background())
}

// run is one call: the hand-over, the accounts, the lock, then the seed pass of every account.
func (c *seedCall) run(ctx context.Context) int {
	if code, done := c.prepare(ctx); done {
		return code
	}
	if code, done := c.plan(ctx); done {
		return code
	}
	return c.execute(ctx)
}

// prepare reads the configuration and decides the hand-over, before any write.
func (c *seedCall) prepare(ctx context.Context) (int, bool) {
	spaces, err := core.ReadSpaces(c.native.conf)
	if err != nil {
		return c.fail(err.Error()), true
	}
	c.spaces = spaces
	c.bySlug = map[string]core.Espace{}
	for _, space := range spaces.Spaces {
		c.bySlug[space.Slug] = space
	}
	trial, _, err := c.native.db.Setting(ctx, demoMarkerKey)
	if err != nil {
		return c.fail(err.Error()), true
	}
	c.registry, err = newConnectorRegistry(c.native.rt.tr, trial == "1")
	if err != nil {
		return c.fail(err.Error()), true
	}
	// a seed pass signals nothing (`cmd_amorcer` passes no notifier), so only a connector that Go cannot
	// open hands the line over — never a notification mode.
	ported := map[string]bool{}
	for _, name := range c.registry.Names() {
		ported[name] = true
	}
	if code, _ := core.CollectHandover(core.CollectHandoverInput{
		Accounts: c.filteredAccounts(), NativeProvider: func(provider string) bool { return ported[provider] },
	}); code != "" {
		return handToPython(c.native, c.v, c.stdout, c.stderr), true
	}
	return 0, false
}

// plan syncs the spaces and accounts, then answers a call that has no account to seed.
func (c *seedCall) plan(ctx context.Context) (int, bool) {
	synced, err := c.native.db.SyncSpaceAccounts(ctx, c.spaces)
	if err != nil {
		return c.fail(err.Error()), true
	}
	c.synced = synced
	if len(c.filteredAccounts()) == 0 {
		data := objectOf(fld("fait", core.BoolValue(false)), //nolint:misspell // internal key, translated at the boundary
			fld("raison", core.StringValue(c.native.rt.tr.T("msg.services_collecte.no_account")))) //nolint:misspell // internal key, translated at the boundary
		return c.succeed(data), true
	}
	return 0, false
}

// execute takes the collection lock, then runs the seed pass of every account.
func (c *seedCall) execute(ctx context.Context) int {
	lock, err := c.native.db.NewCollectionLock(ctx, core.CollectLockMails)
	if err != nil {
		return c.fail(err.Error())
	}
	if !lock.Acquire() {
		data := objectOf(fld("fait", core.BoolValue(false)), //nolint:misspell // internal key, translated at the boundary
			fld("raison", core.StringValue(c.native.rt.tr.T("msg.services_collecte.already_running")))) //nolint:misspell // internal key, translated at the boundary
		return c.succeed(data)
	}
	defer lock.Release()
	accounts := c.filteredAccounts()
	if len(accounts) == 1 {
		report, rerr := c.runAccount(ctx, accounts[0])
		if rerr != nil {
			return c.failure(rerr)
		}
		report.Set("fait", core.BoolValue(true))                 //nolint:misspell // internal key, translated at the boundary
		report.Set("compte", core.StringValue(accounts[0].Slug)) //nolint:misspell // internal key, translated at the boundary
		return c.succeed(core.ObjectValue(report))
	}
	return c.succeed(c.runMany(ctx, accounts))
}

// runMany seeds every account; an error of one account is its own answer and never stops the others.
func (c *seedCall) runMany(ctx context.Context, accounts []core.Compte) core.Value {
	perAccount := core.NewOrderedObject()
	for _, account := range accounts {
		report, err := c.runAccount(ctx, account)
		if err != nil {
			report = core.NewOrderedObject(fld("erreur", //nolint:misspell // internal key, translated at the boundary
				core.StringValue(core.TruncateRunesPrefix(err.Error(), 250))))
		}
		perAccount.Set(account.Slug, core.ObjectValue(report))
	}
	return objectOf(
		fld("fait", core.BoolValue(true)),               //nolint:misspell // internal key, translated at the boundary
		fld("multi_comptes", core.BoolValue(true)),      //nolint:misspell // internal key, translated at the boundary
		fld("par_compte", core.ObjectValue(perAccount)), //nolint:misspell // internal key, translated at the boundary
	)
}

// runAccount seeds one account and answers its report.
func (c *seedCall) runAccount(ctx context.Context, account core.Compte) (core.OrderedObject, error) {
	conn, err := openConnector(c.native.db, c.registry, account.Provider, &account, c.environment())
	if err != nil {
		return core.OrderedObject{}, err
	}
	result, err := c.native.db.RunCollection(ctx, conn, c.seedPassConfig(account))
	if err != nil {
		return core.OrderedObject{}, err
	}
	return collectReport(result), nil
}

// seedPassConfig is the pass configuration of one account: real mode, a seed pass, no conversation loop.
func (c *seedCall) seedPassConfig(account core.Compte) store.PassConfig {
	conf := c.native.conf
	section := core.CollectSection
	synced := c.synced.Accounts[account.Slug]
	accountID, spaceID := synced.AccountID, synced.SpaceID
	calendars := account.Agendas
	if calendars == "" {
		calendars = gmailCalendars(conf)
	}
	noteChats := account.ChatsNotes
	if noteChats == "" {
		noteChats = conf.Opt(section, "chats_notes") //nolint:misspell // stored setting name shared with Python
	}
	schedules, _ := core.ReadScheduleTable(conf)
	start, end, weekdays, _ := core.CollectionWindow(conf)
	return store.PassConfig{
		Mode: "reel", DryRun: c.dryRun, Seed: true, Conversation: false, //nolint:misspell // stored mode shared with Python
		MailLimit:              confIntValue(conf, section, "top_mails", 25),           //nolint:misspell // stored setting name shared with Python
		CalendarDays:           confIntValue(conf, section, "jours_agenda", 14),        //nolint:misspell // stored setting name shared with Python
		TeamChannelDays:        confIntValue(conf, section, "jours_canaux_equipe", 14), //nolint:misspell // stored setting name shared with Python
		TeamChannelIntervalMin: 0,                                                      // a seed pass rereads every team channel: no interval holds it back
		Calendars:              calendars, NoteChatsRaw: noteChats,
		ReactionLimit:       confIntValue(conf, section, "reactions_par_passe", 2),       //nolint:misspell // stored setting name shared with Python
		ReactionIntervalMin: confIntValue(conf, section, "reactions_intervalle_min", 10), //nolint:misspell // stored setting name shared with Python
		ReactionDays:        confIntValue(conf, section, "reactions_jours", 14),          //nolint:misspell // stored setting name shared with Python
		AccountID:           &accountID, SpaceID: &spaceID,
		WindowStartHour: start, WindowEndHour: end, WindowWeekdaysOnly: weekdays,
		ConversationPauseSec: confIntValue(conf, section, "conversation_secondes", 15), //nolint:misspell // stored setting name shared with Python
		LoopMaxSeconds:       core.DefaultLoopMaxSeconds,
		SpacesBySlug:         c.bySlug, Schedules: schedules, Location: c.native.rt.loc,
		DefaultCountryCode: conf.Opt("general", "default_country_code"), DefaultMark: conf.Opt("general", "marque_defaut"), //nolint:misspell // stored setting name shared with Python
		WriteJournal: readWriteJournal(), Translator: c.native.rt.tr,
		Now:       func() string { return core.ToUTCISO(time.Now()) },
		OnWarning: func(w string) { c.warnings = append(c.warnings, w) },
	}
}

// filteredAccounts are the active accounts the CLI filters keep, in file order.
func (c *seedCall) filteredAccounts() []core.Compte {
	filter := core.AccountFilter{Space: c.v.text("espace"), Category: c.v.text("categorie"), //nolint:misspell // internal dest names
		Account: c.v.text("compte"), Tool: c.v.text("outil"), Connector: c.v.text("connecteur")} //nolint:misspell // internal dest names
	return core.FilterAccounts(c.spaces.Accounts, c.bySlug, filter, true)
}

// environment is what an adapter is opened with; openConnector gives it the vault of its account.
func (c *seedCall) environment() connectors.Environment {
	return connectors.Environment{Config: c.native.conf, Clock: collectClock{},
		Translator: c.native.rt.tr, Transport: processTransport()}
}

// succeed answers the call.
func (c *seedCall) succeed(data core.Value) int {
	return succeed(c.native, c.internal, data, c.warnings, c.wantJSON, c.stdout, c.stderr)
}

// fail refuses the call with a usage reason.
func (c *seedCall) fail(reason string) int {
	return failUsage(c.native, c.internal, reason, c.wantJSON, c.stdout, c.stderr)
}

// failure answers the call with the failure of the application.
func (c *seedCall) failure(err error) int {
	return writeAppFailure(c.native, c.internal, err, c.wantJSON, c.stdout, c.stderr)
}
