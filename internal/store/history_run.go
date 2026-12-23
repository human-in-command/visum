// One run of the historical backfill (ported from `executer` of `assistant/historique.py`): the sources of the
// window, each behind its cursor, the pages the connector answers, and the conduct that keeps the run bounded —
// the budget stops it cleanly between two calls, a 429 the retry layer could not absorb is retried once then
// stops it, a failing source never stops the others, and what arrived since the last collection pass is left to
// it. The whole run stays behind the history lock; a busy lock answers that another run is in progress.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// HistoryConfig is one run of the historical backfill, everything it reads decided by its caller.
type HistoryConfig struct {
	System             string
	AccountID          *int64 // the account the pages are written for
	SpaceID            *int64
	CursorAccountID    int64  // the account the collection cursors are read for
	CursorScope        string // keeps the backfill cursors of this account apart (core.HistoryCursorScope)
	Days               int
	UntilISO           string // --until, UTC ISO, "" for none
	ChatRefs           []string
	PersonID           *int64 // the chats of one person, mails left out
	WantsChats         bool
	WantsMails         bool
	BudgetSec          *float64
	DryRun             bool
	Resume             bool
	PauseSec           float64 // 0: the default pause
	Progress           bool
	Now                string // the wall-clock instant of the run, UTC ISO
	Monotonic          func() float64
	Sleep              func(ctx context.Context, pause time.Duration) error
	OwnerAddresses     []string
	OwnerPhones        []string
	DefaultCountryCode string
	DefaultMark        string
	WriteJournal       []core.WriteLogEntry
	Location           *time.Location
	Translator         *core.Translator
	OnProgress         func(running HistoryReport) // one progress emission, when Progress is set
}

// Why a run stopped before its last source, as the report says it.
const (
	historyStopBudget      = "budget"
	historyStopRateLimited = "limite_429" //nolint:misspell // report value shared with Python
	historyStopFailures    = "echecs_repetes"
	historyStopDone        = "termine" //nolint:misspell // report value shared with Python
)

// HistoryReport is the counts of one run, the shape the reference reports.
type HistoryReport struct {
	Busy              bool   // another run holds the lock
	Mode              string // "reel" or "a_sec" //nolint:misspell // report value shared with Python
	Days              int
	StartISO          string
	UntilISO          string
	ChatListError     string
	ChatListTruncated bool
	Sources           struct {
		Total, Done, Resumed, Skipped, Unreadable, Failed, OutsideWindow, Remaining int
	}
	Messages struct {
		Read, Inserted, AlreadyKnown, OutsideWindow, LeftToCollection, Errors int
		Unreadable                                                            int // gap fills: mails the window could not read
	}
	PersonsCreated   int
	Recipients       int
	ConnectorCalls   int
	Stop             string
	Finished         bool
	WriteErrors      []string
	CorrectedSenders int
	ElapsedSec       float64
}

// historySource is one source of the run.
type historySource struct {
	key        string // the cursor key, the bound included
	kind       string // "chat", "mails", or "window" (a gap fill of a mail folder, #824)
	channelRef string
	channel    core.SourceChannel
	folder     string
	bound      string // from there the source is still the collection's
}

// historyRun is the mutable state of one run.
type historyRun struct {
	db           *DB
	abilities    core.HistoryAbilities
	cfg          HistoryConfig
	start        string
	t0           float64
	report       HistoryReport
	stop         string
	failures     int
	retried429   bool
	lastProgress float64
	// gap is a fill of the recorded gap gapID (#824): its messages are stored open, its window is the fill's, and the
	// wake-up candidates of its pages are kept on the gap in the page transactions.
	gap   bool
	gapID int64
	fill  core.GapFill
	// setAside counts the unreadable mails that got a gap of their own: they do not fail the fill.
	setAside int
}

// RunHistory runs one historical backfill (`executer`). The abilities are those of the connector the caller
// resolved — each half nil when the connector reads none of it; the caller already refused a connector with
// no history at all.
func (d *DB) RunHistory(ctx context.Context, cfg HistoryConfig, abilities core.HistoryAbilities) (HistoryReport, error) {
	if !abilities.Any() {
		return HistoryReport{}, errors.New("run history: the connector reads no history")
	}
	if cfg.Monotonic == nil {
		return HistoryReport{}, errors.New("run history: a clock is required")
	}
	run := &historyRun{db: d, abilities: abilities, cfg: cfg, t0: cfg.Monotonic()}
	run.start = core.HistoryWindowStart(cfg.Now, cfg.Days)
	run.report = HistoryReport{Mode: "reel", Days: cfg.Days, StartISO: run.start, UntilISO: cfg.UntilISO,
		Stop: historyStopDone} //nolint:misspell // report value shared with Python
	if cfg.DryRun {
		run.report.Mode = "a_sec" //nolint:misspell // report value shared with Python
	}
	lock, err := d.NewCollectionLock(ctx, core.HistorySystem) //nolint:misspell // lock file name shared with Python
	if err != nil {
		return HistoryReport{}, err
	}
	if !lock.Acquire() {
		run.report.Busy = true
		return run.report, nil
	}
	defer lock.Release()
	sources, err := run.plan(ctx)
	if err != nil {
		return HistoryReport{}, err
	}
	run.visit(ctx, sources)
	if !cfg.DryRun && run.report.Messages.Inserted > 0 {
		if corrected, cerr := d.FixSentSenders(ctx); cerr == nil {
			run.report.CorrectedSenders = corrected
		}
	}
	run.report.ElapsedSec = elapsedOf(cfg.Monotonic() - run.t0)
	if cfg.OnProgress != nil {
		cfg.OnProgress(run.report) // the last line, forced
	}
	return run.report, nil
}

// plan decides the sources of the run: the chats of the window, then the two mail folders. A half the connector
// does not read is left out, exactly as the reference turns `o["chats"]` or `o["mails"]` off.
func (r *historyRun) plan(ctx context.Context) ([]historySource, error) {
	cfg := r.cfg
	chats, err := r.planChats(ctx)
	if err != nil {
		return nil, err
	}
	ordered := make([]core.HistorySourceChat, 0, len(chats))
	for _, chat := range chats {
		ordered = append(ordered, core.HistorySourceChat(chat))
	}
	sources := []historySource{}
	for _, chat := range core.OrderHistorySources(ordered) {
		if !core.HistoryChatInWindow(chat.Preview, r.start) {
			r.report.Sources.OutsideWindow++
			continue
		}
		sources = append(sources, historySource{key: core.HistoryChatKey(chat.Channel.Ref), kind: "chat",
			channelRef: chat.Channel.Ref, channel: chat.Channel})
	}
	if cfg.WantsMails && r.abilities.Mails != nil && len(cfg.ChatRefs) == 0 && cfg.PersonID == nil {
		for _, mail := range core.HistoryMailSources {
			sources = append(sources, historySource{key: mail.Key, kind: "mails", folder: mail.Folder})
		}
	}
	r.report.Sources.Total = len(sources)
	for i := range sources {
		sources[i].key = core.HistoryScopedKey(core.HistoryBoundedKey(sources[i].key, cfg.UntilISO), cfg.CursorScope)
	}
	return sources, nil
}

// planChats lists and filters the chat sources requested by the run.
func (r *historyRun) planChats(ctx context.Context) ([]core.HistoryChat, error) {
	cfg := r.cfg
	chats := []core.HistoryChat{}
	if cfg.WantsChats && r.abilities.Chats != nil {
		listed, truncated, err := r.callListChats(ctx)
		switch {
		case err != nil:
			r.report.ChatListError = failureName(err)
		case listed != nil:
			for _, chat := range listed {
				if chat.Channel.Type == core.ChannelTypeChat1a1 || chat.Channel.Type == core.ChannelTypeGroupChat {
					chats = append(chats, chat)
				}
			}
			r.report.ChatListTruncated = truncated
		}
	}
	if refs := cfg.ChatRefs; len(refs) > 0 {
		chats = slices.DeleteFunc(chats, func(c core.HistoryChat) bool {
			return !slices.ContainsFunc(refs, func(ref string) bool { return core.HistoryChatMatches(c.Channel, ref) != "" })
		})
		if len(chats) == 0 && r.stop == "" {
			reason := strings.Join(refs, ", ")
			if cfg.Translator != nil {
				reason = cfg.Translator.T("msg.historique.no_chat_match", core.StringParam("refs", reason))
			}
			return nil, &core.AppError{Code: "channel_not_found", Reason: reason}
		}
	}
	if cfg.PersonID != nil {
		idents, err := r.db.personIdentities(ctx, *cfg.PersonID, cfg.DefaultCountryCode)
		if err != nil {
			return nil, err
		}
		chats = slices.DeleteFunc(chats, func(c core.HistoryChat) bool {
			return !core.HistoryChatConcerned(c.Channel, idents)
		})
	}
	return chats, nil
}

// callListChats lists the chats under the conduct of a call: the budget first, one pause after.
func (r *historyRun) callListChats(ctx context.Context) ([]core.HistoryChat, bool, error) {
	if r.budgetSpent() {
		r.stop = historyStopBudget
		return nil, false, nil
	}
	r.report.ConnectorCalls++
	chats, truncated, err := r.abilities.Chats.ListHistoryChats(ctx)
	if err == nil {
		r.retried429 = false
		_ = r.pause(ctx)
	}
	return chats, truncated, err
}

// visit runs the sources in order, each behind its collection bound.
func (r *historyRun) visit(ctx context.Context, sources []historySource) {
	cursors, _, err := r.db.ReadCursors(ctx, r.cfg.System, r.cfg.CursorAccountID)
	if err != nil {
		r.stop = historyStopFailures
		return
	}
	lastPass, _ := r.db.LastCompletePassStart(ctx, r.cfg.System)
	for i := range sources {
		// a connector without the bound leaves nothing to the collection: everything read is kept
		// a gap fill ignores the collection bound: the gap is what the collection left out (#824)
		seeded, bound := false, ""
		if r.abilities.Bound != nil && !r.gap {
			seeded, bound = r.abilities.Bound.HistoryCollectionBound(cursors, sources[i].kind, sources[i].channelRef)
		}
		if seeded {
			sources[i].bound = bound
			if sources[i].bound == "" {
				sources[i].bound = lastPass
			}
		}
	}
	for _, src := range sources {
		if r.stop != "" {
			break
		}
		r.visitSource(ctx, src)
		if r.stop == historyStopBudget || r.stop == historyStopRateLimited {
			break
		}
	}
	if r.stop != "" {
		r.report.Stop = r.stop
	}
	done := r.report.Sources.Done + r.report.Sources.Resumed + r.report.Sources.Skipped +
		r.report.Sources.Unreadable + r.report.Sources.Failed
	r.report.Sources.Remaining = max(0, r.report.Sources.Total-done)
	r.report.Finished = r.report.Stop == historyStopDone && r.report.Sources.Remaining == 0 //nolint:misspell // report values shared with Python
}

// visitSource runs one source under its cursor, page after page.
func (r *historyRun) visitSource(ctx context.Context, src historySource) {
	cursor, err := r.db.ReadHistoryCursor(ctx, src.key)
	if err != nil {
		r.report.Sources.Failed++
		r.failures++
		return
	}
	if r.gap {
		cursor = gapResumeCursor(cursor)
	}
	decision := core.HistoryResumeDecision(cursor, r.cfg.Resume || r.gap, r.start)
	if decision.Action == core.HistoryResumeSkip {
		r.report.Sources.Skipped++
		if decision.Unreadable {
			r.report.Sources.Unreadable++
		}
		return
	}
	before, suite, read, inserted := decision.Before, decision.Suite, 0, 0
	if before == "" {
		before = r.cfg.UntilISO
	}
	if decision.Action == core.HistoryResumeBelow && cursor != nil {
		read, inserted = cursor.Read, cursor.Inserted
	}
	failed, unreadable, finished := false, false, false
	for !finished && r.stop == "" {
		page, err := r.readPage(ctx, src, suite, before)
		if r.stop != "" {
			break
		}
		if err != nil {
			r.failedSource(ctx, src, err, &failed, &unreadable)
			break
		}
		finished = r.writePage(ctx, src, page, before, suite, &read, &inserted, &failed)
		if failed {
			break
		}
		before, suite = core.HistoryOlderBound(page.Oldest, before), page.Next
	}
	if r.stop == historyStopBudget || r.stop == historyStopRateLimited {
		return
	}
	switch {
	case unreadable:
		r.report.Sources.Unreadable++
	case failed:
		r.report.Sources.Failed++
		r.failures++
		if r.failures >= core.HistoryMaxFailures {
			r.stop = historyStopFailures
		}
	default:
		if decision.Action == core.HistoryResumeBelow {
			r.report.Sources.Resumed++
		} else {
			r.report.Sources.Done++
		}
		r.failures = 0
	}
}

// failedSource applies the conduct to an error of a page: an unreadable source (403) is marked outside a page,
// too many failures stop the run.
func (r *historyRun) failedSource(ctx context.Context, src historySource, err error, failed, unreadable *bool) {
	conduct := core.HistoryErrorConduct(r.statusOf(err), r.retried429, r.failures)
	switch conduct {
	case core.HistoryConductUnreadable:
		*unreadable = true
		if !r.cfg.DryRun {
			_ = r.db.WriteHistoryCursor(ctx, src.key, core.HistoryCursor{
				State: "illisible", Start: r.start, Updated: r.cfg.Now}, r.cfg.Now) //nolint:misspell // stored state shared with Python
		}
	case core.HistoryConductStop:
		r.stop = historyStopFailures
		*failed = true
	case core.HistoryConductRetry429, core.HistoryConductRateLimited, core.HistoryConductSourceFailed:
		*failed = true
	}
}

// writePage writes one page of a source and folds its counts into the report. It answers whether the source is
// exhausted, and marks a failed write on the source.
func (r *historyRun) writePage(ctx context.Context, src historySource, page historyAnswer, before, suite string,
	read, inserted *int, failed *bool) bool {
	r.report.Messages.Read += len(page.Messages)
	if r.gap {
		r.report.Messages.Unreadable += len(page.Unreadable)
	}
	until := r.cfg.UntilISO
	if r.gap {
		until = core.GapFillEnd(until) // the fill's window is inclusive; the partition's end is not
	}
	// A gap folder is bounded by its connector, on the date the server received each mail: the date a mail carries is
	// its sender's, and would drop a mail that is late or wrongly dated.
	kept, outside, left := page.Messages, []core.SourceMessage(nil), []core.SourceMessage(nil)
	if !r.gap || src.kind != "window" {
		kept, outside, left = core.HistoryPartition(page.Messages, r.start, until, src.bound)
	}
	var setAside []core.CollectionGap
	if r.gap {
		setAside = core.SetAsideGaps(r.fill, page.SetAside)
	}
	r.report.Messages.OutsideWindow += len(outside)
	r.report.Messages.LeftToCollection += len(left)
	*read += len(page.Messages)
	oldestNext := core.HistoryOlderBound(page.Oldest, before)
	savedSuite := core.HistoryReusableSuite(page.Next)
	if page.Done && len(outside) > 0 {
		savedSuite = core.HistoryReusableSuite(suite)
	}
	state, cursor := "en_cours", core.HistoryCursor{Start: r.start, //nolint:misspell // stored state shared with Python
		Read: *read, Inserted: *inserted, Updated: r.cfg.Now}
	if oldestNext != "" {
		cursor.Oldest = &oldestNext // an empty bound stays null in the saved cursor, as in the reference
	}
	if page.Done {
		state = "fait" //nolint:misspell // stored state shared with Python
	}
	cursor.State, cursor.Suite = state, savedSuite
	counts, err := r.db.WriteHistoryPage(ctx, HistoryPageWrite{
		System: r.cfg.System, AccountID: r.cfg.AccountID, SpaceID: r.cfg.SpaceID, Now: r.cfg.Now,
		Channels: page.Channels, Messages: kept, CursorKey: src.key, Cursor: cursor, DryRun: r.cfg.DryRun,
		OwnerAddresses: r.cfg.OwnerAddresses, OwnerPhones: r.cfg.OwnerPhones,
		DefaultCountryCode: r.cfg.DefaultCountryCode, DefaultMark: r.cfg.DefaultMark,
		WriteJournal: r.cfg.WriteJournal, Location: r.cfg.Location, Translator: r.cfg.Translator,
		GapID: r.gapID, SetAside: setAside,
	})
	if err != nil {
		r.report.Messages.Errors += len(kept)
		r.report.WriteErrors = append(r.report.WriteErrors, failureName(err))
		*failed = true
		return false
	}
	r.setAside += len(setAside)
	*inserted += counts.Inserted
	r.report.Messages.Inserted += counts.Inserted
	r.report.Messages.AlreadyKnown += counts.AlreadyKnown
	r.report.Messages.Errors += counts.Errors
	r.report.Recipients += counts.Recipients
	r.report.PersonsCreated += counts.PersonsCreated
	r.failures = 0
	r.emitProgress()
	return page.Done
}

// historyAnswer is one page of one source, in the shape the run works on.
type historyAnswer struct {
	Messages   []core.SourceMessage
	Channels   []core.SourceChannel
	Next       string
	Oldest     string
	Done       bool
	Unreadable []string // refs of the page's mails that could not be read (gap fills count them)
	SetAside   []core.CollectionGap
}

// readPage reads one page of one source: the budget is checked before the call, a 429 is retried once.
func (r *historyRun) readPage(ctx context.Context, src historySource, suite, before string) (historyAnswer, error) {
	if r.budgetSpent() {
		r.stop = historyStopBudget
		return historyAnswer{}, nil
	}
	r.report.ConnectorCalls++
	page, err := r.pageOf(ctx, src, suite, before)
	if err == nil {
		r.retried429 = false
		_ = r.pause(ctx)
		return page, nil
	}
	if r.statusOf(err) != 429 ||
		core.HistoryErrorConduct(429, r.retried429, r.failures) == core.HistoryConductRateLimited {
		if r.statusOf(err) == 429 {
			r.stop = historyStopRateLimited
		}
		return historyAnswer{}, err
	}
	r.retried429 = true
	if perr := r.sleepFor(ctx, core.History429PauseSec); perr != nil {
		return historyAnswer{}, perr
	}
	return r.readPage(ctx, src, suite, before)
}

// pageOf reads one page of one source, chat or mails.
func (r *historyRun) pageOf(ctx context.Context, src historySource, suite, before string) (historyAnswer, error) {
	if src.kind == "window" {
		page, err := r.abilities.Window.PageHistoryWindow(ctx, src.folder, r.start, r.cfg.UntilISO, suite)
		if err != nil {
			return historyAnswer{}, err
		}
		return historyAnswer{Messages: page.Messages, Channels: page.Channels, Next: page.Next,
			Oldest: page.Oldest, Done: page.Done || page.Next == "", Unreadable: page.Unreadable,
			SetAside: page.SetAside}, nil
	}
	if src.kind == "chat" {
		page, err := r.abilities.Chats.PageHistoryChat(ctx, src.channelRef, suite, before)
		if err != nil {
			return historyAnswer{}, err
		}
		return historyAnswer{Messages: page.Messages, Channels: []core.SourceChannel{src.channel},
			Next: page.Next, Oldest: page.Oldest,
			Done: core.HistoryPageDone(page.Oldest, r.start, page.Next)}, nil
	}
	page, err := r.abilities.Mails.PageHistoryMails(ctx, src.folder, suite, before, r.start)
	if err != nil {
		return historyAnswer{}, err
	}
	return historyAnswer{Messages: page.Messages, Channels: page.Channels, Next: page.Next,
		Oldest: page.Oldest, Done: page.Done || page.Next == ""}, nil
}

// budgetSpent says whether the run ran out of its budget.
func (r *historyRun) budgetSpent() bool {
	if r.cfg.BudgetSec == nil {
		return false
	}
	return core.HistoryBudgetSpent(r.cfg.Monotonic()-r.t0, *r.cfg.BudgetSec)
}

// pause sleeps the pause of the run between two calls.
func (r *historyRun) pause(ctx context.Context) error {
	return r.sleepFor(ctx, r.pauseSeconds())
}

// pauseSeconds is the pause between two calls, the default when none was asked.
func (r *historyRun) pauseSeconds() float64 {
	if r.cfg.PauseSec > 0 {
		return r.cfg.PauseSec
	}
	return core.HistoryPauseSec
}

// sleepFor sleeps a pause of the run, nothing when the run cannot sleep.
func (r *historyRun) sleepFor(ctx context.Context, sec float64) error {
	if r.cfg.Sleep == nil || sec <= 0 {
		return nil
	}
	return r.cfg.Sleep(ctx, time.Duration(sec*float64(time.Second)))
}

// emitProgress emits one progress line when enough seconds passed since the last one.
func (r *historyRun) emitProgress() {
	if !r.cfg.Progress || r.cfg.OnProgress == nil {
		return
	}
	if !core.HistoryProgressDue(r.cfg.Monotonic()-r.t0, r.lastProgress, 30, false) {
		return
	}
	r.lastProgress = r.cfg.Monotonic() - r.t0
	r.cfg.OnProgress(r.report)
}

// statusOf is the HTTP status of a failure of the connector, 0 when it got no answer.
func (r *historyRun) statusOf(err error) int {
	var failure *core.ConnectorError
	if errors.As(err, &failure) {
		return failure.Status
	}
	return 0
}

// personIdentities reads the identities of one person, normalized: only an identity decides that a chat
// concerns them.
func (d *DB) personIdentities(ctx context.Context, personID int64, defaultCountryCode string) (core.HistoryIdentities, error) {
	rows := []core.StoredIdentity{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		found, err := c.QueryContext(ctx,
			"SELECT type, valeur FROM identite WHERE personne_id=? AND valide_au IS NULL", personID)
		if err != nil {
			return err
		}
		defer func() { _ = found.Close() }()
		for found.Next() {
			var kind, value string
			if err := found.Scan(&kind, &value); err != nil {
				return err
			}
			rows = append(rows, core.StoredIdentity{Kind: kind, Value: value})
		}
		return found.Err()
	})
	if err != nil {
		return core.HistoryIdentities{}, err
	}
	return core.HistoryIdentitiesOf(rows, defaultCountryCode), nil
}

// failureName names a failure for the report, without its message: the Python exception class name
// for connector failures, the error code for application failures, or "error".
func failureName(err error) string {
	var failure *core.ConnectorError
	if errors.As(err, &failure) {
		return connectorErrorClass(failure)
	}
	var app *core.AppError
	if errors.As(err, &app) && app.Code != "" {
		return app.Code
	}
	return "error"
}

// elapsedOf renders the elapsed seconds of a run, one decimal at most.
func elapsedOf(sec float64) float64 {
	return float64(int64(sec*10)) / 10
}
