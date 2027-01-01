package main

import (
	"context"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type collectRun struct {
	call     *collectCall
	plan     core.CollectPlan
	mode     string
	notifier core.WakeupNotifier
	passed   map[string]bool // the accounts whose pass of this run had no error: their gaps may be filled (#825)
	failed   []accountFailure
}

type accountFailure struct {
	account string
	code    string
	text    string
}

func (r *collectRun) passedAccounts() map[string]bool {
	if r.passed == nil {
		r.passed = map[string]bool{}
	}
	return r.passed
}

func (r *collectRun) answer(ctx context.Context) int {
	c := r.call
	if !r.plan.SeveralAccounts() {
		report, err := r.runTarget(ctx, r.plan.Targets[0], true)
		if err != nil {
			return c.appFailure(err)
		}
		target := r.plan.Targets[0]
		report.Set("fait", core.BoolValue(true))                               //nolint:misspell // internal key, translated at the boundary
		report.Set("voie", core.StringValue(r.plan.Route))                     //nolint:misspell // internal key, translated at the boundary
		report.Set(core.SectionAccount, core.StringValue(target.Account.Slug)) //nolint:misspell // internal key, translated at the boundary
		report.Set(core.SectionSpace, core.StringValue(target.Account.Space))  //nolint:misspell // internal key, translated at the boundary
		report.Set("gap_fills", r.gapFills(ctx))
		if marks := r.marks(ctx); marks.Kind != core.ValueNull {
			report.Set("marks", marks)
		}
		if !r.passedAccounts()[target.Account.Slug] {
			return c.refusePass(r.failed)
		}
		return c.succeed(core.ObjectValue(report))
	}
	many := r.runMany(ctx)
	if many.Kind == core.ValueObject {
		many.Object.Set("gap_fills", r.gapFills(ctx))
		if marks := r.marks(ctx); marks.Kind != core.ValueNull {
			many.Object.Set("marks", marks)
		}
	}
	if len(r.passedAccounts()) == 0 {
		return c.refusePass(r.failed)
	}
	return c.succeed(many)
}

// One account's error never stops the others: it is named in the warnings,
// and the pass answers ok while one account at least was read.
func (r *collectRun) runMany(ctx context.Context) core.Value {
	perAccount := core.NewOrderedObject()
	names := []core.Value{}
	failures := []core.Value{}
	targets := r.plan.Targets
	for _, account := range r.call.filteredAccounts() {
		slug := account.Slug
		if slices.Contains(r.plan.Unread, slug) {
			names = append(names, core.StringValue(slug))
			perAccount.Set(slug, core.ObjectValue(r.call.unreadEntry(account)))
			continue
		}
		if len(targets) == 0 || targets[0].Account.Slug != slug {
			continue
		}
		target := targets[0]
		targets = targets[1:]
		names = append(names, core.StringValue(slug))
		report, err := r.runTarget(ctx, target, len(targets) == 0)
		message := ""
		if err != nil {
			message = core.TruncateRunesPrefix(err.Error(), 250)
			report = core.NewOrderedObject(fld("espace", core.StringValue(target.Account.Space)), //nolint:misspell // internal key, translated at the boundary
				fld("provider", core.StringValue(target.Account.Provider)), fld("erreur", core.StringValue(message))) //nolint:misspell // internal key, translated at the boundary
			r.noteFailure(slug, accountErrorCode(err), message)
		} else {
			report.Set(core.SectionSpace, core.StringValue(target.Account.Space)) //nolint:misspell // internal key, translated at the boundary
			report.Set("provider", core.StringValue(target.Account.Provider))
			message = reportError(report)
		}
		if message != "" {
			failures = append(failures, core.StringValue(slug+" : "+message))
		}
		perAccount.Set(slug, core.ObjectValue(report))
	}
	return objectOf(
		fld("fait", core.BoolValue(true)),               //nolint:misspell // internal key, translated at the boundary
		fld("voie", core.StringValue(r.plan.Route)),     //nolint:misspell // internal key, translated at the boundary
		fld("multi_comptes", core.BoolValue(true)),      //nolint:misspell // internal key, translated at the boundary
		fld("comptes", core.ListValue(names)),           //nolint:misspell // internal key, translated at the boundary
		fld("par_compte", core.ObjectValue(perAccount)), //nolint:misspell // internal key, translated at the boundary
		fld("erreurs", core.ListValue(failures)),        //nolint:misspell // internal key, translated at the boundary
	)
}

func (r *collectRun) noteFailure(slug, code, message string) {
	c := r.call
	r.failed = append(r.failed, accountFailure{account: slug, code: code, text: message})
	c.warnings = append(c.warnings, c.native.rt.tr.T("msg.services_collecte.account_failed",
		core.StringParam("compte", slug), core.StringParam("erreur", message))) //nolint:misspell // internal param names
}

func (r *collectRun) runTarget(ctx context.Context, target core.PlanTarget, indexes bool) (core.OrderedObject, error) {
	c := r.call
	account := target.Account
	conn, err := openConnector(c.native.db, c.registry, account.Provider, &account, c.environment())
	if err != nil {
		return core.OrderedObject{}, err
	}
	stats, hasStats := conn.(core.ConnectorStatistics)
	if hasStats {
		stats.ResetStatistics()
	}
	cfg := r.passConfig(target, indexes)
	if hasStats {
		cfg.RateLimited = func() bool { count, _, _ := throttlingOf(stats.Statistics()); return count > 0 }
	}
	result, err := c.native.db.RunCollection(ctx, conn, cfg)
	if err != nil {
		return core.OrderedObject{}, err
	}
	report := collectReport(result)
	if !hasStats {
		report.Set("stats_connecteur", core.NullValue()) //nolint:misspell // internal key, translated at the boundary
	} else {
		report.Set("stats_connecteur", core.ObjectValue(stats.Statistics())) //nolint:misspell // internal key, translated at the boundary
	}
	if !r.plan.SeveralAccounts() {
		line, lerr := r.noteThrottling(ctx, stats, hasStats)
		if lerr != nil {
			return core.OrderedObject{}, lerr
		}
		report.Set("limitation", line) //nolint:misspell // internal key, translated at the boundary
	}
	if text := reportError(report); text != "" {
		r.noteFailure(account.Slug, passErrorCode(text), text)
	} else {
		r.passedAccounts()[account.Slug] = true
	}
	return report, nil
}

func (r *collectRun) noteThrottling(ctx context.Context, stats core.ConnectorStatistics, hasStats bool) (core.Value, error) {
	c := r.call
	if c.dryRun {
		return core.NullValue(), nil
	}
	count, retryAfter, seen := 0, 0.0, "?"
	if hasStats {
		count, retryAfter, seen = throttlingOf(stats.Statistics())
	}
	outcome, err := c.native.db.RecordRateLimit(ctx, r.plan.Genre, count, retryAfter, core.ToUTCISO(time.Now()))
	if err != nil || count == 0 {
		return core.NullValue(), err
	}
	line := c.native.rt.tr.T("msg.services_collecte.provider_throttled", core.IntParam("n", int64(count)),
		core.StringParam("retry_after", seen), core.StringParam("genre", r.plan.Genre),
		core.IntParam("pause", int64(outcome.PauseSeconds)), core.IntParam("recul", int64(outcome.NextBackoffSeconds)))
	c.warnings = append(c.warnings, line)
	return core.StringValue(line), nil
}

func throttlingOf(stats core.OrderedObject) (int, float64, string) {
	count, retryAfter, shown := 0, 0.0, "?"
	if v, ok := stats.Get("http_429"); ok && v.Kind == core.ValueInt {
		count = int(v.Int)
	}
	if v, ok := stats.Get("retry_after_max_s"); ok {
		retryAfter = numberOf(v)
		if retryAfter != 0 {
			shown = strconv.FormatFloat(retryAfter, 'f', -1, 64)
		}
	}
	return count, retryAfter, shown
}

func numberOf(v core.Value) float64 {
	switch v.Kind { //nolint:exhaustive // only the numbers count
	case core.ValueInt:
		return float64(v.Int)
	case core.ValueFloat:
		return v.Float
	}
	return 0
}

func reportError(report core.OrderedObject) string {
	if v, ok := report.Get("erreur"); ok && v.Kind == core.ValueString { //nolint:misspell // internal key, translated at the boundary
		return v.Text
	}
	return ""
}

func (r *collectRun) passConfig(target core.PlanTarget, indexes bool) store.PassConfig {
	c := r.call
	conf := c.native.conf
	opts := core.PassOptionsFor(target, c.teams, c.force)
	synced := c.synced.Accounts[target.Account.Slug]
	section := core.CollectSection
	calendars := core.CalendarsOf(target.Account, gmailCalendars(conf))
	noteChats := target.Account.ChatsNotes
	if noteChats == "" {
		noteChats = conf.Opt(section, core.KeyNotesChats)
	}
	schedules, _ := core.ReadScheduleTable(conf)
	cfg := store.PassConfig{
		Mode: r.mode, DryRun: c.dryRun, Conversation: c.teams && !c.v.flag("sans_conversation"), //nolint:misspell // internal dest name
		PassOptions: opts.PassOptions, ForceTeamChannels: opts.ForceTeamChannels,
		MailLimit: confIntValue(conf, section, "top_mails", 25), CalendarDays: confIntValue(conf, section, core.KeyCalendarDays, 14),
		TeamChannelDays:        confIntValue(conf, section, core.KeyTeamChannelDays, 14),
		TeamChannelIntervalMin: confIntValue(conf, section, core.KeyTeamChannelIntervalMin, 5),
		Calendars:              calendars, NoteChatsRaw: noteChats,
		ReactionLimit:       confIntValue(conf, section, core.KeyReactionsPerPass, 2),
		ReactionIntervalMin: confIntValue(conf, section, core.KeyReactionIntervalMin, 10),
		ReactionDays:        confIntValue(conf, section, core.KeyReactionDays, 14),
		AccountID:           rowID(synced.AccountID), SpaceID: rowID(synced.SpaceID),
		WindowStartHour: c.window.StartHour, WindowEndHour: c.window.EndHour, WindowWeekdaysOnly: c.window.WeekdaysOnly,
		ConversationPauseSec: confIntValue(conf, section, core.KeyConversationSeconds, 15), LoopMaxSeconds: r.plan.LimitSec,
		SpacesBySlug: c.bySlug, Schedules: schedules, Location: c.native.rt.loc,
		DefaultCountryCode: conf.Opt("general", "default_country_code"), DefaultMark: conf.Opt("general", core.KeyDefaultMark),
		WriteJournal: readWriteJournal(c.native), Translator: c.native.rt.tr, Notifier: r.notifier,
		Now:       func() string { return core.ToUTCISO(time.Now()) },
		OnWarning: func(w string) { c.warnings = append(c.warnings, w) },
	}
	if indexes {
		cfg.Indexer = c.indexer(cfg)
	}
	return cfg
}

func gmailCalendars(conf *core.INIFile) string {
	if v, ok := conf.Value("gmail", core.KeyCalendars); ok {
		return v
	}
	return "*"
}

// A journal that cannot be read gives nothing, on purpose.
func readWriteJournal(native nativeRead) []core.WriteLogEntry {
	data, err := os.ReadFile(journalPathFor(native))
	if err != nil {
		return []core.WriteLogEntry{}
	}
	return core.ParseWriteJournal(string(data))
}
