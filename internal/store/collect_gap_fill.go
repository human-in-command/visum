// Each page keeps its wake-up candidates in its own transaction; the planner marks the gap filled in the
// same transaction as its writes. A dry run writes nothing.

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type GapFillRun struct {
	History    HistoryConfig
	Abilities  core.HistoryAbilities
	Wake       PassWakeupOptions
	Location   *time.Location
	Translator *core.Translator
}

// Exactly one of Filled, Failed, Cut holds; none on a dry run or a busy lock (which still sets Cut).
type GapFillOutcome struct {
	Report HistoryReport
	Filled bool
	Failed bool
	// Why it failed, or the reservation of a filled one (core.GapFillNothingRead).
	Reason         string
	GivenUp        bool
	Cut            bool
	Wakeups        []WakeupReportLine
	PendingSignals []WakeupSignal // delivered by the caller after commit, as a pass does
}

// A gap fill keeps its own cursor position, apart from the backfill's sources.
const gapCursorPrefix = "gap:"

func gapCursorKey(gapID int64) string { return fmt.Sprintf("%s%d", gapCursorPrefix, gapID) }

func (d *DB) GapCandidates(ctx context.Context) ([]core.GapCandidate, error) {
	var rows []map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var qerr error
		rows, qerr = rowMap(ctx, c,
			"SELECT g.*, cp.slug FROM collection_gap g LEFT JOIN compte cp ON cp.id=g.account_id "+
				"WHERE g.filled_at IS NULL ORDER BY g.recorded_at, g.id")
		return qerr
	})
	if err != nil {
		return nil, fmt.Errorf("read the gaps to fill: %w", err)
	}
	gaps := gapsFromRows(rows)
	out := make([]core.GapCandidate, 0, len(gaps))
	for _, gap := range gaps {
		candidate := core.GapCandidate{Gap: gap, Attempts: gap.FillAttempts}
		cursor, cerr := d.ReadHistoryCursor(ctx, gapCursorKey(gap.ID))
		if cerr != nil {
			return nil, cerr
		}
		if cursor != nil && cursor.State == "en_cours" && cursor.Oldest != nil {
			candidate.Cursor = *cursor.Oldest
		}
		out = append(out, candidate)
	}
	return out, nil
}

// Only a cut fill resumes; any other starts again, safe because a re-read is idempotent.
func gapResumeCursor(cursor *core.HistoryCursor) *core.HistoryCursor {
	if cursor != nil && (cursor.State == "fait" || cursor.State == "illisible") {
		return nil
	}
	return cursor
}

func (d *DB) FillGap(ctx context.Context, fill core.GapFill, run GapFillRun) (GapFillOutcome, error) {
	if run.History.Monotonic == nil {
		return GapFillOutcome{}, errors.New("fill a gap: a clock is required")
	}
	lock, err := d.NewCollectionLock(ctx, core.HistorySystem)
	if err != nil {
		return GapFillOutcome{}, err
	}
	held, err := lock.Acquire()
	if err != nil {
		return GapFillOutcome{}, fmt.Errorf("take the history lock: %w", err)
	}
	if !held {
		return GapFillOutcome{Cut: true, Reason: "busy", Report: HistoryReport{Busy: true}}, nil
	}
	defer lock.Release()
	hr := &historyRun{db: d, abilities: run.Abilities, cfg: run.History, start: fill.From,
		t0: run.History.Monotonic(), gap: true, gapID: fill.Gap.ID,
		fill: fill}
	hr.cfg.UntilISO = fill.To
	hr.report = HistoryReport{Mode: "reel", Days: run.History.Days, StartISO: fill.From, //nolint:misspell // report value shared with Python
		UntilISO: fill.To, Stop: historyStopDone} //nolint:misspell // report value shared with Python
	if run.History.DryRun {
		hr.report.Mode = "a_sec" //nolint:misspell // report value shared with Python
	}
	src, found := hr.gapSource(ctx, fill, gapCursorKey(fill.Gap.ID))
	if !found {
		if hr.stop != "" {
			return gapOutcome(hr, GapFillOutcome{Cut: true}), nil
		}
		return d.gapFailure(ctx, fill, run, hr, "channel_not_found")
	}
	hr.visitSource(ctx, src)
	return d.settleGapFill(ctx, fill, run, hr)
}

// found is false for a chat not listed, or a listing cut by the budget (hr.stop says so).
func (r *historyRun) gapSource(ctx context.Context, fill core.GapFill, key string) (historySource, bool) {
	if !fill.Chat {
		if r.abilities.Window == nil {
			return historySource{}, false
		}
		return historySource{key: key, kind: "window", folder: fill.Gap.Channel}, true
	}
	if r.abilities.Chats == nil {
		return historySource{}, false
	}
	chats, _, err := r.callListChats(context.WithoutCancel(ctx))
	if err != nil {
		r.report.ChatListError = failureName(err)
		return historySource{}, false
	}
	for _, chat := range chats {
		if chat.Channel.Ref == fill.Gap.Channel {
			return historySource{key: key, kind: "chat", channelRef: chat.Channel.Ref, channel: chat.Channel}, true
		}
	}
	return historySource{}, false
}

func (d *DB) settleGapFill(ctx context.Context, fill core.GapFill, run GapFillRun,
	hr *historyRun) (GapFillOutcome, error) {
	rep := hr.report
	unreadable := rep.Messages.Unreadable - hr.setAside
	if (rep.Messages.Errors > 0 || unreadable > 0) && !run.History.DryRun {
		// a page moved the cursor past a message it did not write or read: the window is read again from the top
		if rerr := d.restartGapWindow(ctx, fill.Gap.ID, run.History.Now); rerr != nil {
			return GapFillOutcome{}, rerr
		}
	}
	verdict := core.GapFillVerdict(core.GapFillReadFacts{
		Stopped:           hr.stop == historyStopBudget || hr.stop == historyStopRateLimited,
		SourcesRead:       rep.Sources.Done + rep.Sources.Resumed,
		SourcesFailed:     rep.Sources.Failed,
		SourcesUnreadable: rep.Sources.Unreadable,
		MessageErrors:     rep.Messages.Errors,
		Unreadable:        unreadable,
	})
	if verdict == "" && !run.History.DryRun && core.GapMailMissing(fill, rep.Messages.Read, rep.Messages.Inserted) {
		verdict = core.GapFillMailNotFound
	}
	switch verdict {
	case "":
	case core.GapFillCut:
		return gapOutcome(hr, GapFillOutcome{Cut: true}), nil
	default:
		return d.gapFailure(ctx, fill, run, hr, verdict)
	}
	if run.History.DryRun {
		return gapOutcome(hr, GapFillOutcome{}), nil
	}
	var lines []WakeupReportLine
	var signals []WakeupSignal
	err := d.tx(ctx, func(c *sql.Conn) error {
		var perr error
		lines, signals, perr = d.planGapOnConn(ctx, c, fill, run)
		if perr != nil {
			return perr
		}
		_, uerr := c.ExecContext(ctx, "UPDATE collection_gap SET filled_at=? WHERE id=?", run.History.Now, fill.Gap.ID)
		return uerr
	})
	if err != nil {
		hr.report.WriteErrors = append(hr.report.WriteErrors, failureName(err))
		return d.gapFailure(ctx, fill, run, hr, "planning_failed")
	}
	reservation := core.GapFillReservation(fill, rep.Messages.Read, rep.Messages.Unreadable)
	return gapOutcome(hr, GapFillOutcome{Filled: true, Reason: reservation, Wakeups: lines, PendingSignals: signals}), nil
}

func (d *DB) planGapOnConn(ctx context.Context, c *sql.Conn, fill core.GapFill,
	run GapFillRun) ([]WakeupReportLine, []WakeupSignal, error) {
	candidates, err := gapWakeupsOnConn(ctx, c, fill.Gap.ID)
	if err != nil {
		return nil, nil, err
	}
	pending, err := pendingGapWakeupsOnConn(ctx, c, candidates)
	if err != nil {
		return nil, nil, err
	}
	opts := run.Wake
	opts.NewMessages = pending
	if opts.Now == "" {
		opts.Now = run.History.Now
	}
	out, err := d.planAndEmitPassWakeupsOnConn(ctx, c, opts)
	if err != nil {
		return nil, nil, err
	}
	ids := map[int64]bool{}
	for _, m := range pending {
		ids[m.ID] = true
	}
	detail := core.GapFillDetail(fill, run.Location, run.Translator)
	for _, line := range out.Wakeups {
		carries, xerr := wakeupCarriesOnConn(ctx, c, line.WakeupID, ids)
		if xerr != nil {
			return nil, nil, xerr
		}
		if carries {
			if aerr := d.appendWakeupDetailOnConn(ctx, c, line.WakeupID, detail); aerr != nil {
				return nil, nil, aerr
			}
		}
	}
	if _, derr := c.ExecContext(ctx, "DELETE FROM collection_gap_wakeup WHERE gap_id=?", fill.Gap.ID); derr != nil {
		return nil, nil, derr
	}
	return out.Wakeups, out.PendingSignals, nil
}

// On the last attempt the kept candidates are planned anyway, so one unreadable mail does not cost
// the other wake-ups; the gap is not marked filled. A dry run counts nothing.
func (d *DB) gapFailure(ctx context.Context, fill core.GapFill, run GapFillRun, hr *historyRun,
	reason string) (GapFillOutcome, error) {
	outcome := GapFillOutcome{Failed: true, Reason: reason}
	if hr.cfg.DryRun {
		return gapOutcome(hr, outcome), nil
	}
	const readAttempts = "SELECT fill_attempts FROM collection_gap WHERE id=?"
	var attempts int64
	if err := d.db.QueryRowContext(ctx, readAttempts, hr.gapID).Scan(&attempts); err != nil {
		return GapFillOutcome{}, fmt.Errorf("read the attempts of a gap: %w", err)
	}
	next, givenUp := core.GapFillNextAttempts(int(attempts), true)
	outcome.GivenUp = givenUp
	var givenUpAt any
	if givenUp {
		givenUpAt = d.nowISO()
	}
	if !givenUp {
		if err := countGapAttempt(ctx, d.db, next, givenUpAt, hr.gapID); err != nil {
			return GapFillOutcome{}, err
		}
		return gapOutcome(hr, outcome), nil
	}
	var lines []WakeupReportLine
	var signals []WakeupSignal
	err := d.tx(ctx, func(c *sql.Conn) error {
		var perr error
		lines, signals, perr = d.planGapOnConn(ctx, c, fill, run)
		if perr != nil {
			return perr
		}
		return countGapAttempt(ctx, c, next, givenUpAt, hr.gapID)
	})
	if err != nil {
		// the candidates could not be planned: the attempt is still counted, the wake-ups stay kept for a hand fill
		hr.report.WriteErrors = append(hr.report.WriteErrors, failureName(err))
		if cerr := countGapAttempt(ctx, d.db, next, givenUpAt, hr.gapID); cerr != nil {
			return GapFillOutcome{}, cerr
		}
		return gapOutcome(hr, outcome), nil
	}
	outcome.Wakeups, outcome.PendingSignals = lines, signals
	return gapOutcome(hr, outcome), nil
}

func countGapAttempt(ctx context.Context, x interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, attempts int, givenUpAt any, gapID int64) error {
	const countAttempt = "UPDATE collection_gap SET fill_attempts=?, " +
		"fill_given_up_at=COALESCE(?, fill_given_up_at) WHERE id=?"
	if _, err := x.ExecContext(ctx, countAttempt, attempts, givenUpAt, gapID); err != nil {
		return fmt.Errorf("count a failed fill: %w", err)
	}
	return nil
}

func gapOutcome(hr *historyRun, out GapFillOutcome) GapFillOutcome {
	out.Report = hr.report
	out.Report.ElapsedSec = elapsedOf(hr.cfg.Monotonic() - hr.t0)
	return out
}

// A message read again by a later run is the same candidate: the first one is kept.
func insertGapWakeupsOnConn(ctx context.Context, c *sql.Conn, gapID int64, messages []core.WakeupMessage) error {
	const insert = "INSERT OR IGNORE INTO collection_gap_wakeup(gap_id, message_id, payload) VALUES (?,?,?)"
	for _, m := range messages {
		payload, err := json.Marshal(m)
		if err != nil {
			return fmt.Errorf("keep a wake-up candidate of a gap: %w", err)
		}
		if _, err := c.ExecContext(ctx, insert, gapID, m.ID, string(payload)); err != nil {
			return fmt.Errorf("keep a wake-up candidate of a gap: %w", err)
		}
	}
	return nil
}

func gapWakeupsOnConn(ctx context.Context, c *sql.Conn, gapID int64) ([]core.WakeupMessage, error) {
	rows, err := c.QueryContext(ctx, "SELECT payload FROM collection_gap_wakeup WHERE gap_id=? ORDER BY message_id", gapID)
	if err != nil {
		return nil, fmt.Errorf("read the wake-up candidates of a gap: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []core.WakeupMessage
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, fmt.Errorf("read the wake-up candidates of a gap: %w", err)
		}
		var m core.WakeupMessage
		if err := json.Unmarshal([]byte(payload), &m); err != nil {
			return nil, fmt.Errorf("decode a wake-up candidate of a gap: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the wake-up candidates of a gap: %w", err)
	}
	return core.GapWakeupsOf(out), nil
}

type GapFillsRun struct {
	Now       string // UTC ISO
	Read      map[string]core.GapReaders
	Passed    map[core.GapSource]bool
	BudgetSec int  // the run's budget in seconds; 0 is the planner's
	DryRun    bool // plan only: nothing is read or written
	// Resolve gives the run of one gap, false when its connector or account is not reachable now (reason no_reader).
	Resolve func(ctx context.Context, gap core.RecordedGap) (GapFillRun, bool)
}

type GapLookup int

const (
	GapFound GapLookup = iota
	GapNotFound
	GapAlready
)

// The plan is returned whole; outcomes match its fills in order, up to the first cut or budget stop.
func (d *DB) RunGapFills(ctx context.Context, in GapFillsRun) (core.GapFillPlan, []GapFillOutcome, error) {
	candidates, err := d.GapCandidates(ctx)
	if err != nil {
		return core.GapFillPlan{}, nil, err
	}
	plan := core.PlanGapFills(core.GapFillInput{Now: in.Now, Gaps: candidates, Read: in.Read, Passed: in.Passed})
	if in.BudgetSec > 0 {
		plan.BudgetSec = in.BudgetSec
	}
	if in.DryRun {
		return plan, nil, nil
	}
	outcomes := make([]GapFillOutcome, 0, len(plan.Fills))
	var t0 float64
	started := false
	for _, fill := range plan.Fills {
		run, ok := in.Resolve(ctx, fill.Gap)
		if !ok {
			outcomes = append(outcomes, GapFillOutcome{Reason: core.GapSkipNoReader})
			continue
		}
		if run.History.Monotonic == nil {
			return plan, outcomes, errors.New("fill the gaps: a clock is required")
		}
		if !started {
			t0, started = run.History.Monotonic(), true
		}
		// the planner's budget is for the whole run: each fill gets what the previous ones left
		left := float64(plan.BudgetSec) - (run.History.Monotonic() - t0)
		if left <= 0 {
			outcomes = append(outcomes, GapFillOutcome{Reason: core.GapSkipBudget})
			break
		}
		run.History.BudgetSec = &left
		out, ferr := d.FillGap(ctx, fill, run)
		if ferr != nil {
			return plan, outcomes, ferr
		}
		outcomes = append(outcomes, out)
		if out.Cut {
			break
		}
	}
	return plan, outcomes, nil
}

// By hand, past the age limit and the give-up (force); a dry run plans the gap and reads nothing.
func (d *DB) FillGapByID(ctx context.Context, id int64, in GapFillsRun) (core.GapFill, GapFillOutcome, GapLookup, error) {
	candidate, lookup, err := d.gapCandidateByID(ctx, id)
	if err != nil || lookup != GapFound {
		return core.GapFill{}, GapFillOutcome{}, lookup, err
	}
	fill, reason := core.GapFillOfGap(candidate, core.GapFillInput{Now: in.Now,
		Gaps: []core.GapCandidate{candidate}, Read: in.Read, Passed: in.Passed}, true)
	if reason != "" {
		return fill, GapFillOutcome{Reason: reason}, GapFound, nil
	}
	if in.DryRun {
		return fill, GapFillOutcome{}, GapFound, nil
	}
	run, ok := in.Resolve(ctx, fill.Gap)
	if !ok {
		return fill, GapFillOutcome{Reason: core.GapSkipNoReader}, GapFound, nil
	}
	budget := in.BudgetSec
	if budget <= 0 {
		budget = core.GapFillBudgetSec
	}
	left := float64(budget)
	run.History.BudgetSec = &left
	out, ferr := d.FillGap(ctx, fill, run)
	return fill, out, GapFound, ferr
}

func (d *DB) gapCandidateByID(ctx context.Context, id int64) (core.GapCandidate, GapLookup, error) {
	var rows []map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var qerr error
		rows, qerr = rowMap(ctx, c,
			"SELECT g.*, cp.slug FROM collection_gap g LEFT JOIN compte cp ON cp.id=g.account_id WHERE g.id=?", id)
		return qerr
	})
	if err != nil {
		return core.GapCandidate{}, GapNotFound, fmt.Errorf("read a gap: %w", err)
	}
	if len(rows) == 0 {
		return core.GapCandidate{}, GapNotFound, nil
	}
	gap := gapsFromRows(rows)[0]
	if gap.FilledAt != "" {
		return core.GapCandidate{}, GapAlready, nil
	}
	candidate := core.GapCandidate{Gap: gap, Attempts: gap.FillAttempts}
	cursor, cerr := d.ReadHistoryCursor(ctx, gapCursorKey(gap.ID))
	if cerr != nil {
		return core.GapCandidate{}, GapNotFound, cerr
	}
	if cursor != nil && cursor.State == "en_cours" && cursor.Oldest != nil {
		candidate.Cursor = *cursor.Oldest
	}
	return candidate, GapFound, nil
}

// Restarting from the top is safe: written messages are known and their candidates kept once.
func (d *DB) restartGapWindow(ctx context.Context, gapID int64, nowISO string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		return setCursorOnConn(ctx, c, historySystemName, gapCursorKey(gapID), "{}", 0, nowISO)
	})
}

func pendingGapWakeupsOnConn(ctx context.Context, c *sql.Conn,
	candidates []core.WakeupMessage) ([]core.WakeupMessage, error) {
	ids := make([]int64, len(candidates))
	for i, m := range candidates {
		ids[i] = m.ID
	}
	open, err := openMessageIDsOnConn(ctx, c, ids)
	if err != nil {
		return nil, err
	}
	answered, err := answeredMessageIDsOnConn(ctx, c, ids)
	if err != nil {
		return nil, err
	}
	return core.GapWakeupsPending(candidates, open, answered), nil
}

func openMessageIDsOnConn(ctx context.Context, c *sql.Conn, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	unique := uniqueInt64s(ids)
	if len(unique) == 0 {
		return out, nil
	}
	args := make([]any, len(unique))
	for i, id := range unique {
		args[i] = id
	}
	rows, err := rowMap(ctx, c, "SELECT id FROM message WHERE id IN ("+placeHolders(len(unique))+
		") AND (statut IN ('nouveau','a_lire','a_repondre') OR de_titulaire=1)", args...)
	if err != nil {
		return nil, fmt.Errorf("read the open messages of a gap: %w", err)
	}
	for _, r := range rows {
		out[mustInt(r, "id")] = true
	}
	return out, nil
}

func wakeupCarriesOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, ids map[int64]bool) (bool, error) {
	rows, err := rowMap(ctx, c, "SELECT message_id FROM reveil_message WHERE reveil_id=?", wakeupID)
	if err != nil {
		return false, fmt.Errorf("read the messages of a wake-up: %w", err)
	}
	for _, r := range rows {
		if ids[mustInt(r, "message_id")] {
			return true, nil
		}
	}
	return false, nil
}
