// `collection seed` stores what the sources already hold as closed items: no wake-up, no conversation loop.
package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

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

func collectionSeedVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	call := &seedCall{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr,
		dryRun: v.flag("a_sec")} //nolint:misspell // internal dest name
	return call.run(context.Background())
}

func (c *seedCall) run(ctx context.Context) int {
	if code, done := c.prepare(ctx); done {
		return code
	}
	if code, done := c.plan(ctx); done {
		return code
	}
	return c.execute(ctx)
}

// Runs before any write.
func (c *seedCall) prepare(ctx context.Context) (int, bool) {
	spaces, err := readSpacesOrConfigError(c.native.conf)
	if err != nil {
		return c.failure(err), true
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
		return c.failure(err), true
	}
	return 0, false
}

func (c *seedCall) plan(ctx context.Context) (int, bool) {
	synced, err := syncedOrStored(ctx, c.native.db, c.spaces, c.dryRun)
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

func (c *seedCall) execute(ctx context.Context) int {
	lock, err := c.native.db.NewCollectionLock(ctx, core.CollectLockMails)
	if err != nil {
		return c.fail(err.Error())
	}
	held, err := lock.Acquire()
	if err != nil {
		return c.failure(fmt.Errorf("take the collection lock: %w", err))
	}
	if !held {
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
		if text := reportError(report); text != "" {
			return c.failure(noAccountReadError(c.native.rt.tr,
				[]accountFailure{{account: accounts[0].Slug, code: passErrorCode(text), text: text}}))
		}
		report.Set("fait", core.BoolValue(true))                            //nolint:misspell // internal key, translated at the boundary
		report.Set(core.SectionAccount, core.StringValue(accounts[0].Slug)) //nolint:misspell // internal key, translated at the boundary
		return c.succeed(core.ObjectValue(report))
	}
	many, failed := c.runMany(ctx, accounts)
	if len(failed) == len(accounts) {
		return c.failure(noAccountReadError(c.native.rt.tr, failed))
	}
	for _, f := range failed {
		c.warnings = append(c.warnings, c.native.rt.tr.T("msg.services_collecte.account_failed",
			core.StringParam("compte", f.account), core.StringParam("erreur", f.text))) //nolint:misspell // internal param names
	}
	return c.succeed(many)
}

// An error of one account is its own answer and never stops the others.
func (c *seedCall) runMany(ctx context.Context, accounts []core.Compte) (core.Value, []accountFailure) {
	perAccount := core.NewOrderedObject()
	var failed []accountFailure
	for _, account := range accounts {
		report, err := c.runAccount(ctx, account)
		if err != nil {
			message := core.TruncateRunesPrefix(err.Error(), 250)
			report = core.NewOrderedObject(fld("erreur", core.StringValue(message))) //nolint:misspell // internal key, translated at the boundary
			failed = append(failed, accountFailure{account: account.Slug, code: accountErrorCode(err), text: message})
		} else if text := reportError(report); text != "" {
			failed = append(failed, accountFailure{account: account.Slug, code: passErrorCode(text), text: text})
		}
		perAccount.Set(account.Slug, core.ObjectValue(report))
	}
	return objectOf(
		fld("fait", core.BoolValue(true)),               //nolint:misspell // internal key, translated at the boundary
		fld("multi_comptes", core.BoolValue(true)),      //nolint:misspell // internal key, translated at the boundary
		fld("par_compte", core.ObjectValue(perAccount)), //nolint:misspell // internal key, translated at the boundary
	), failed
}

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

func (c *seedCall) seedPassConfig(account core.Compte) store.PassConfig {
	conf := c.native.conf
	section := core.CollectSection
	synced := c.synced.Accounts[account.Slug]
	calendars := core.CalendarsOf(account, gmailCalendars(conf))
	noteChats := account.ChatsNotes
	if noteChats == "" {
		noteChats = conf.Opt(section, core.KeyNotesChats) //nolint:misspell // stored setting name shared with Python
	}
	schedules, _ := core.ReadScheduleTable(conf)
	start, end, weekdays, _ := core.CollectionWindow(conf)
	return store.PassConfig{
		Mode: "reel", DryRun: c.dryRun, Seed: true, Conversation: false, //nolint:misspell // stored mode shared with Python
		MailLimit:              confIntValue(conf, section, "top_mails", 25),             //nolint:misspell // stored setting name shared with Python
		CalendarDays:           confIntValue(conf, section, core.KeyCalendarDays, 14),    //nolint:misspell // stored setting name shared with Python
		TeamChannelDays:        confIntValue(conf, section, core.KeyTeamChannelDays, 14), //nolint:misspell // stored setting name shared with Python
		TeamChannelIntervalMin: 0,                                                        // a seed pass rereads every team channel: no interval holds it back
		Calendars:              calendars, NoteChatsRaw: noteChats,
		ReactionLimit:       confIntValue(conf, section, core.KeyReactionsPerPass, 2),     //nolint:misspell // stored setting name shared with Python
		ReactionIntervalMin: confIntValue(conf, section, core.KeyReactionIntervalMin, 10), //nolint:misspell // stored setting name shared with Python
		ReactionDays:        confIntValue(conf, section, core.KeyReactionDays, 14),        //nolint:misspell // stored setting name shared with Python
		AccountID:           rowID(synced.AccountID), SpaceID: rowID(synced.SpaceID),
		WindowStartHour: start, WindowEndHour: end, WindowWeekdaysOnly: weekdays,
		ConversationPauseSec: confIntValue(conf, section, core.KeyConversationSeconds, 15), //nolint:misspell // stored setting name shared with Python
		LoopMaxSeconds:       core.DefaultLoopMaxSeconds,
		SpacesBySlug:         c.bySlug, Schedules: schedules, Location: c.native.rt.loc,
		DefaultCountryCode: conf.Opt("general", "default_country_code"), DefaultMark: conf.Opt("general", core.KeyDefaultMark), //nolint:misspell // stored setting name shared with Python
		WriteJournal: readWriteJournal(c.native), Translator: c.native.rt.tr,
		Now:       func() string { return core.ToUTCISO(time.Now()) },
		OnWarning: func(w string) { c.warnings = append(c.warnings, w) },
	}
}

func (c *seedCall) filteredAccounts() []core.Compte {
	filter := core.AccountFilter{Space: c.v.text("espace"), Category: c.v.text("categorie"), //nolint:misspell // internal dest names
		Account: c.v.text("compte"), Tool: c.v.text("outil"), Connector: c.v.text("connecteur")} //nolint:misspell // internal dest names
	return core.FilterAccounts(c.spaces.Accounts, c.bySlug, filter, true)
}

// No vault here: openConnector adds the one of each account.
func (c *seedCall) environment() connectors.Environment {
	return connectors.Environment{Config: c.native.conf, Clock: collectClock{},
		Translator: c.native.rt.tr, Transport: processTransport()}
}

func (c *seedCall) succeed(data core.Value) int {
	return succeed(c.native, c.internal, data, c.warnings, c.wantJSON, c.stdout, c.stderr)
}

func (c *seedCall) fail(reason string) int {
	return failUsage(c.native, c.internal, reason, c.wantJSON, c.stdout, c.stderr)
}

func (c *seedCall) failure(err error) int {
	return writeAppFailure(c.native, c.internal, err, c.wantJSON, c.stdout, c.stderr)
}
