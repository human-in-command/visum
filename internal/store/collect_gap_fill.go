// The fill of recorded gaps by the history backfill (#824): one planned gap is read over its window in gap mode (the
// messages stored open, the collection bound ignored). Each page keeps the wake-up candidates it inserted on the gap,
// in its own transaction; at the end, the planner runs on all of them and marks the gap filled in the same
// transaction. A failed fill counts an attempt on its ledger row and gives the gap up at the limit; a cut one keeps
// its position per gap and its candidates, and resumes at the next run. Nothing is written on a dry run. The verdicts
// are decided in core; this file reads and writes.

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

// GapFillRun is what one fill needs from its caller: the conduct of the history run (budget, clock, pauses, owner
// addresses, the write journal), the abilities of the gap's connector, and the wake-up options of the planning (the
// pass kind and label the caller gives its run, and the window of the owner).
type GapFillRun struct {
	History    HistoryConfig
	Abilities  core.HistoryAbilities
	Wake       PassWakeupOptions
	Location   *time.Location
	Translator *core.Translator
}

// GapFillOutcome is what one fill did. Exactly one of Filled, Failed and Cut holds, or none when the fill was a dry
// run or its lock was busy (then Cut is set too: the next run tries it).
type GapFillOutcome struct {
	Report HistoryReport
	Filled bool
	Failed bool
	// Reason is why a failed fill failed (a core.GapFill* verdict, "planning_failed" or "channel_not_found"), or the
	// reservation of a filled one (core.GapFillNothingRead).
	Reason         string
	GivenUp        bool // this failed attempt reached the limit
	Cut            bool // the budget, a rate limit or a busy lock stopped it: it resumes next run
	Wakeups        []WakeupReportLine
	PendingSignals []WakeupSignal // delivered by the caller after commit, as a pass does
}

// gapCursorPrefix starts the cursor key of every gap: a fill keeps its own position, apart from the backfill's sources.
const gapCursorPrefix = "gap:"

// gapCursorKey is the cursor key of one gap.
func gapCursorKey(gapID int64) string { return fmt.Sprintf("%s%d", gapCursorPrefix, gapID) }

// GapCandidates lists the gaps not filled, oldest first, with their failed attempts and the position a cut fill resumes
// from, for core.PlanGapFills. Strictly read-only.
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

// gapResumeCursor is the cursor a gap fill resumes from: a cut fill keeps its position; a fill whose window was read to
// the end, or that met an unreadable source, starts again (a re-read is idempotent: the messages are known, and the
// planner runs once, when the fill ends).
func gapResumeCursor(cursor *core.HistoryCursor) *core.HistoryCursor {
	if cursor != nil && (cursor.State == "fait" || cursor.State == "illisible") {
		return nil
	}
	return cursor
}

// FillGap runs one planned fill (core.PlanGapFills): it reads the gap's chat or folder over the planned window, then
// either plans the candidates and marks the gap filled, counts a failed attempt, or keeps a cut position.
func (d *DB) FillGap(ctx context.Context, fill core.GapFill, run GapFillRun) (GapFillOutcome, error) {
	if run.History.Monotonic == nil {
		return GapFillOutcome{}, errors.New("fill a gap: a clock is required")
	}
	lock, err := d.NewCollectionLock(ctx, core.HistorySystem)
	if err != nil {
		return GapFillOutcome{}, err
	}
	if !lock.Acquire() {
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

// gapSource is the source of a gap: its chat from the connector's listing, or its mail folder read by the window port.
// found is false when the chat is not listed (or the listing was cut by the budget: hr.stop says so).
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

// settleGapFill decides how the fill ended from what its read reported, then plans its candidates and marks it filled.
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

// planGapOnConn plans the candidates a gap carries, then clears them: the planner runs on the pending ones, and the
// wake-ups that link one of those messages get the gap's name. The caller marks the gap filled, or not.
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

// gapFailure counts one failed attempt on the gap ledger row, and says whether this one gives the gap up. On that last
// attempt the candidates kept so far are planned anyway, so that one unreadable mail does not cost the wake-ups of the
// others; the gap is not marked filled. A dry run counts nothing.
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

// countGapAttempt writes the attempt count of a gap, and the instant it was given up when givenUpAt is set.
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

// gapOutcome completes an outcome with the report of the read.
func gapOutcome(hr *historyRun, out GapFillOutcome) GapFillOutcome {
	out.Report = hr.report
	out.Report.ElapsedSec = elapsedOf(hr.cfg.Monotonic() - hr.t0)
	return out
}

// insertGapWakeupsOnConn keeps the wake-up candidates of one page on its gap, inside the page's transaction. A message
// read again by a later run is the same candidate: the first one is kept.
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

// gapWakeupsOnConn reads the candidates a gap carries from every run that read its window.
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

// GapFillsRun is one run of the gap fills: the ledger's gaps are planned by core.PlanGapFills from what this run could
// read (Read, Passed), and each planned fill runs in turn with the run Resolve gives its gap (its connector, its account,
// its history conduct). A fill that is cut stops the run; the next one waits for the next run.
type GapFillsRun struct {
	Now       string // UTC ISO
	Read      map[string]core.GapReaders
	Passed    map[core.GapSource]bool
	BudgetSec int  // the run's budget in seconds; 0 is the planner's
	DryRun    bool // plan only: nothing is read or written
	// Resolve gives the run of one gap, false when its connector or account is not reachable now (reason no_reader).
	Resolve func(ctx context.Context, gap core.RecordedGap) (GapFillRun, bool)
}

// GapLookup says what a by-hand fill of one gap found.
type GapLookup int

const (
	GapFound    GapLookup = iota
	GapNotFound           // no such gap in the ledger
	GapAlready            // the gap is filled already
)

// RunGapFills plans the gap fills of this run and runs them in order. The plan is returned whole, so the report can
// name what was left out. The outcomes match the plan's fills in order, one per fill up to the first cut or budget
// stop; the fills after that are not run, and the report names them as waiting for the next run.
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

// FillGapByID runs one gap by hand, past the age limit and the give-up (core.GapFillOfGap with force). It answers
// GapNotFound for an unknown gap, GapAlready for a filled one, and otherwise the outcome of the fill, or the reason
// the gap has no fill (Reason set, nothing run). A dry run plans the gap and reads nothing, as RunGapFills does. The
// fill has the planner's budget of the run (core.GapFillBudgetSec when none is given), as the fills of a run do.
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

// gapCandidateByID is one gap of the ledger as a candidate: GapNotFound, or GapAlready when it is filled.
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

// restartGapWindow sends the next run of a gap to the top of its window: the cursor of the gap is emptied, the messages
// already written are known again and their candidates are kept once.
func (d *DB) restartGapWindow(ctx context.Context, gapID int64, nowISO string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		return setCursorOnConn(ctx, c, historySystemName, gapCursorKey(gapID), "{}", 0, nowISO)
	})
}

// pendingGapWakeupsOnConn is the candidates a planning takes: those whose message is still open or owner's, answered
// ones marked as such (core.GapWakeupsPending).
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

// openMessageIDsOnConn is the set of the given messages still open or owner's: the test of a postponed message.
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

// wakeupCarriesOnConn says whether a wake-up links one of the given messages: the gap's name goes only to those.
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
