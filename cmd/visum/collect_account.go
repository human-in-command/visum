// Running the accounts of one `collect` call (`cmd_collecter` after the plan): the pass configuration of each account,
// its connector, its statistics and the back-off they ask for, and the isolation of one account's error from the
// others when several are visited.
package main

import (
	"context"
	"os"
	"strconv"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// collectRun is one call that has its plan, its lock and its notifier.
type collectRun struct {
	call     *collectCall
	plan     core.CollectPlan
	mode     string
	notifier core.WakeupNotifier
	passed   map[string]bool // the accounts whose pass of this run had no error: their gaps may be filled (#825)
	failed   []accountFailure
}

// accountFailure is an account whose pass of this run failed: its stable error code and the text it is told with.
type accountFailure struct {
	account string
	code    string
	text    string
}

// passedAccounts is the set of accounts that had a good pass in this run; never nil.
func (r *collectRun) passedAccounts() map[string]bool {
	if r.passed == nil {
		r.passed = map[string]bool{}
	}
	return r.passed
}

// answer runs the targets and writes the report: the flat report of a single account, or the report per account.
func (r *collectRun) answer(ctx context.Context) int {
	c := r.call
	if len(r.plan.Targets) == 1 {
		report, err := r.runTarget(ctx, r.plan.Targets[0], true)
		if err != nil {
			return c.appFailure(err)
		}
		target := r.plan.Targets[0]
		report.Set("fait", core.BoolValue(true))                     //nolint:misspell // internal key, translated at the boundary
		report.Set("voie", core.StringValue(r.plan.Route))           //nolint:misspell // internal key, translated at the boundary
		report.Set("compte", core.StringValue(target.Account.Slug))  //nolint:misspell // internal key, translated at the boundary
		report.Set("espace", core.StringValue(target.Account.Space)) //nolint:misspell // internal key, translated at the boundary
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

// runMany visits every target; an error of one account is its own answer and never stops the others. A failed account
// is named in the warnings: the pass goes on, and it answers ok while one account at least was read.
func (r *collectRun) runMany(ctx context.Context) core.Value {
	perAccount := core.NewOrderedObject()
	names := make([]core.Value, 0, len(r.plan.Targets))
	failures := []core.Value{}
	for i, target := range r.plan.Targets {
		slug := target.Account.Slug
		names = append(names, core.StringValue(slug))
		report, err := r.runTarget(ctx, target, i == len(r.plan.Targets)-1)
		message := ""
		if err != nil {
			message = core.TruncateRunesPrefix(err.Error(), 250)
			report = core.NewOrderedObject(fld("espace", core.StringValue(target.Account.Space)), //nolint:misspell // internal key, translated at the boundary
				fld("provider", core.StringValue(target.Account.Provider)), fld("erreur", core.StringValue(message))) //nolint:misspell // internal key, translated at the boundary
			r.noteFailure(slug, accountErrorCode(err), message)
		} else {
			report.Set("espace", core.StringValue(target.Account.Space)) //nolint:misspell // internal key, translated at the boundary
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

// noteFailure says that the pass of an account failed: the warning names it, and the run keeps it for the answer.
func (r *collectRun) noteFailure(slug, code, message string) {
	c := r.call
	r.failed = append(r.failed, accountFailure{account: slug, code: code, text: message})
	c.warnings = append(c.warnings, c.native.rt.tr.T("msg.services_collecte.account_failed",
		core.StringParam("compte", slug), core.StringParam("erreur", message))) //nolint:misspell // internal param names
}

// runTarget runs the pass of one account and answers its report. indexes says whether this pass may close with the
// search indexing (the last account of a call).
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
	if len(r.plan.Targets) == 1 {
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

// noteThrottling is the throttling balance of a pass (`_noter_limitation`): a 429 seen backs the next passes off, a quiet
// pass resets the back-off. It answers the line to report, or null.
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

// throttlingOf reads the 429 count and the longest Retry-After out of the statistics of a connector. The third
// answer is the Retry-After as the line shows it ("?" when the provider gave none).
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

// numberOf is a number value as a float, 0 for any other value.
func numberOf(v core.Value) float64 {
	switch v.Kind { //nolint:exhaustive // only the numbers count
	case core.ValueInt:
		return float64(v.Int)
	case core.ValueFloat:
		return v.Float
	}
	return 0
}

// reportError is the `erreur` text of a report, "" when it has none.
func reportError(report core.OrderedObject) string {
	if v, ok := report.Get("erreur"); ok && v.Kind == core.ValueString { //nolint:misspell // internal key, translated at the boundary
		return v.Text
	}
	return ""
}

// passConfig is the pass configuration of one target, from the call and the configuration file.
func (r *collectRun) passConfig(target core.PlanTarget, indexes bool) store.PassConfig {
	c := r.call
	conf := c.native.conf
	opts := core.PassOptionsFor(target, c.teams, c.force)
	synced := c.synced.Accounts[target.Account.Slug]
	accountID, spaceID := synced.AccountID, synced.SpaceID
	section := core.CollectSection
	calendars := core.CalendarsOf(target.Account, gmailCalendars(conf))
	noteChats := target.Account.ChatsNotes
	if noteChats == "" {
		noteChats = conf.Opt(section, "chats_notes")
	}
	schedules, _ := core.ReadScheduleTable(conf)
	cfg := store.PassConfig{
		Mode: r.mode, DryRun: c.dryRun, Conversation: c.teams && !c.v.flag("sans_conversation"), //nolint:misspell // internal dest name
		PassOptions: opts.PassOptions, ForceTeamChannels: opts.ForceTeamChannels,
		MailLimit: confIntValue(conf, section, "top_mails", 25), CalendarDays: confIntValue(conf, section, "jours_agenda", 14),
		TeamChannelDays:        confIntValue(conf, section, "jours_canaux_equipe", 14),
		TeamChannelIntervalMin: confIntValue(conf, section, "canaux_equipe_intervalle_min", 5),
		Calendars:              calendars, NoteChatsRaw: noteChats,
		ReactionLimit:       confIntValue(conf, section, "reactions_par_passe", 2),
		ReactionIntervalMin: confIntValue(conf, section, "reactions_intervalle_min", 10),
		ReactionDays:        confIntValue(conf, section, "reactions_jours", 14),
		AccountID:           &accountID, SpaceID: &spaceID,
		WindowStartHour: c.window.StartHour, WindowEndHour: c.window.EndHour, WindowWeekdaysOnly: c.window.WeekdaysOnly,
		ConversationPauseSec: confIntValue(conf, section, "conversation_secondes", 15), LoopMaxSeconds: r.plan.LimitSec,
		SpacesBySlug: c.bySlug, Schedules: schedules, Location: c.native.rt.loc,
		DefaultCountryCode: conf.Opt("general", "default_country_code"), DefaultMark: conf.Opt("general", "marque_defaut"),
		WriteJournal: readWriteJournal(c.native), Translator: c.native.rt.tr, Notifier: r.notifier,
		Now:       func() string { return core.ToUTCISO(time.Now()) },
		OnWarning: func(w string) { c.warnings = append(c.warnings, w) },
	}
	if indexes {
		cfg.Indexer = c.indexer(cfg)
	}
	return cfg
}

// gmailCalendars is the legacy `[gmail] agendas` setting, every calendar by default; core.CalendarsOf reads it for
// Gmail accounts only.
func gmailCalendars(conf *core.INIFile) string {
	if v, ok := conf.Value("gmail", "agendas"); ok {
		return v
	}
	return "*"
}

// readWriteJournal reads `ecritures.log` read-only: nothing when it cannot be read (`lire_journal_ecritures`).
func readWriteJournal(native nativeRead) []core.WriteLogEntry {
	data, err := os.ReadFile(journalPathFor(native))
	if err != nil {
		return []core.WriteLogEntry{}
	}
	return core.ParseWriteJournal(string(data))
}
