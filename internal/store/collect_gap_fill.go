// The fill of recorded gaps by the history backfill (#824): one planned gap is read over its window in gap mode (the
// messages stored open, the collection bound ignored), its wake-up candidates go through the pass planner, and the
// gap is marked filled in the same transaction. A failed fill counts an attempt on its ledger row; a cut one keeps its
// position for the next run. The window, the attempts and the give-up are decided in core; this file reads and writes.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// GapFillRun is what one fill needs from its caller: the conduct of the history run (budget, clock, pauses, owner
// addresses, the write journal), the abilities of the gap's connector, and the wake-up options of the run (its new
// messages are set by the fill).
type GapFillRun struct {
	History    HistoryConfig
	Abilities  core.HistoryAbilities
	Wake       PassWakeupOptions
	Location   *time.Location
	Translator *core.Translator
}

// GapFillOutcome is what one fill did. Exactly one of Filled, Failed and Cut holds, or none when the lock was busy.
type GapFillOutcome struct {
	Report         HistoryReport
	Filled         bool
	Failed         bool
	Reason         string // why a failed fill failed, a stable code or the planner's error text
	GivenUp        bool   // this failed attempt reached the limit
	Cut            bool   // the budget, a rate limit or a busy lock stopped it: it resumes next run
	Wakeups        []WakeupReportLine
	PendingSignals []WakeupSignal // delivered by the caller after commit, as a pass does
}

// gapCursorKey is the cursor key of one gap: a fill keeps its own position, apart from the backfill's sources.
func gapCursorKey(gapID int64) string { return fmt.Sprintf("gap:%d", gapID) }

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
	for i, gap := range gaps {
		candidate := core.GapCandidate{Gap: gap, Attempts: int(mustInt(rows[i], "fill_attempts"))}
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

// FillGap runs one planned fill (core.PlanGapFills): it reads the gap's chat or folder over the planned window, then
// either marks the gap filled with its wake-ups planned, counts a failed attempt, or keeps a cut position.
func (d *DB) FillGap(ctx context.Context, fill core.GapFill, run GapFillRun) (GapFillOutcome, error) {
	if run.History.Monotonic == nil {
		return GapFillOutcome{}, errors.New("fill a gap: a clock is required")
	}
	lock, err := d.NewCollectionLock(ctx, core.HistorySystem)
	if err != nil {
		return GapFillOutcome{}, err
	}
	if !lock.Acquire() {
		return GapFillOutcome{Cut: true, Report: HistoryReport{Busy: true}}, nil
	}
	defer lock.Release()
	hr := &historyRun{db: d, abilities: run.Abilities, cfg: run.History, start: fill.From, t0: run.History.Monotonic(),
		gap: true}
	hr.cfg.UntilISO = fill.To
	hr.report = HistoryReport{Mode: "reel", Days: run.History.Days, StartISO: fill.From, //nolint:misspell // report value shared with Python
		UntilISO: fill.To, Stop: historyStopDone} //nolint:misspell // report value shared with Python
	if run.History.DryRun {
		hr.report.Mode = "a_sec" //nolint:misspell // report value shared with Python
	}
	src, found := hr.gapSource(ctx, fill, gapCursorKey(fill.Gap.ID))
	if !found {
		if hr.stop != "" {
			return d.gapOutcome(hr, GapFillOutcome{Cut: true}, fill, ""), nil
		}
		return d.gapFailure(ctx, hr, fill, "channel_not_found")
	}
	hr.visitSource(ctx, src)
	return d.settleGapFill(ctx, fill, run, hr)
}

// gapSource is the source of a gap: its chat from the connector's listing, or its mail folder. found is false when the
// chat is not listed (or the listing was cut by the budget: hr.stop says so).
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

// settleGapFill decides how the fill ended from what its read reported, then records it.
func (d *DB) settleGapFill(ctx context.Context, fill core.GapFill, run GapFillRun,
	hr *historyRun) (GapFillOutcome, error) {
	rep := hr.report
	switch {
	case hr.stop == historyStopBudget || hr.stop == historyStopRateLimited:
		return d.gapOutcome(hr, GapFillOutcome{Cut: true}, fill, ""), nil
	case rep.Sources.Failed > 0 || rep.Sources.Unreadable > 0:
		return d.gapFailure(ctx, hr, fill, "source_unreadable")
	case rep.Sources.Done+rep.Sources.Resumed == 0:
		return d.gapFailure(ctx, hr, fill, "source_not_read")
	}
	if run.History.DryRun {
		return d.gapOutcome(hr, GapFillOutcome{}, fill, ""), nil
	}
	if hr.report.Messages.Inserted > 0 {
		if corrected, cerr := d.FixSentSenders(ctx); cerr == nil {
			hr.report.CorrectedSenders = corrected
		}
	}
	var lines []WakeupReportLine
	var signals []WakeupSignal
	err := d.tx(ctx, func(c *sql.Conn) error {
		opts := run.Wake
		opts.NewMessages = hr.gapWakeups
		opts.PassKind = "gap"
		opts.PassLabel = fill.Gap.Connector
		if opts.Now == "" {
			opts.Now = run.History.Now
		}
		out, perr := d.planAndEmitPassWakeupsOnConn(ctx, c, opts)
		if perr != nil {
			return perr
		}
		lines, signals = out.Wakeups, out.PendingSignals
		detail := core.GapFillDetail(fill, run.Location, run.Translator)
		for _, line := range lines {
			if line.WakeupID != 0 {
				if aerr := d.appendWakeupDetailOnConn(ctx, c, line.WakeupID, detail); aerr != nil {
					return aerr
				}
			}
		}
		_, uerr := c.ExecContext(ctx, "UPDATE collection_gap SET filled_at=? WHERE id=?", run.History.Now, fill.Gap.ID)
		return uerr
	})
	if err != nil {
		return d.gapFailure(ctx, hr, fill, "planning_failed")
	}
	out := d.gapOutcome(hr, GapFillOutcome{Filled: true, Wakeups: lines, PendingSignals: signals}, fill, "")
	return out, nil
}

// gapFailure counts one failed attempt on the gap ledger row, and says whether this one gives the gap up.
func (d *DB) gapFailure(ctx context.Context, hr *historyRun, fill core.GapFill, reason string) (GapFillOutcome, error) {
	outcome := GapFillOutcome{Failed: true, Reason: reason}
	var attempts int64
	const readAttempts = "SELECT fill_attempts FROM collection_gap WHERE id=?"
	if err := d.db.QueryRowContext(ctx, readAttempts, fill.Gap.ID).Scan(&attempts); err != nil {
		return GapFillOutcome{}, fmt.Errorf("read the attempts of a gap: %w", err)
	}
	next, givenUp := core.GapFillNextAttempts(int(attempts), true)
	outcome.GivenUp = givenUp
	var givenUpAt any
	if givenUp {
		givenUpAt = d.nowISO()
	}
	const countAttempt = "UPDATE collection_gap SET fill_attempts=?, " +
		"fill_given_up_at=COALESCE(?, fill_given_up_at) WHERE id=?"
	if _, err := d.db.ExecContext(ctx, countAttempt,
		next, givenUpAt, fill.Gap.ID); err != nil {
		return GapFillOutcome{}, fmt.Errorf("count a failed fill: %w", err)
	}
	return d.gapOutcome(hr, outcome, fill, reason), nil
}

// gapOutcome completes an outcome with the report of the read and the reason of a failure.
func (d *DB) gapOutcome(hr *historyRun, out GapFillOutcome, _ core.GapFill, reason string) GapFillOutcome {
	out.Report = hr.report
	out.Report.ElapsedSec = elapsedOf(hr.cfg.Monotonic() - hr.t0)
	if reason != "" {
		out.Reason = reason
	}
	return out
}

// GapFillsRun is one run of the gap fills: the ledger's gaps are planned by core.PlanGapFills from what this run could
// read (Read, Passed), and each planned fill runs in turn. A fill that is cut stops the run: the next one waits for
// the next run, as the planner's budget says.
type GapFillsRun struct {
	Fill   GapFillRun
	Now    string // UTC ISO
	Read   map[string]core.GapReaders
	Passed map[core.GapSource]bool
}

// RunGapFills plans the gap fills of this run and runs them in order, returning one outcome per fill it ran.
func (d *DB) RunGapFills(ctx context.Context, in GapFillsRun) ([]GapFillOutcome, error) {
	if in.Fill.History.Monotonic == nil {
		return nil, errors.New("fill the gaps: a clock is required")
	}
	candidates, err := d.GapCandidates(ctx)
	if err != nil {
		return nil, err
	}
	plan := core.PlanGapFills(core.GapFillInput{Now: in.Now, Gaps: candidates, Read: in.Read, Passed: in.Passed})
	t0 := in.Fill.History.Monotonic()
	outcomes := make([]GapFillOutcome, 0, len(plan.Fills))
	for _, fill := range plan.Fills {
		// the planner's budget is for the whole run: each fill gets what the previous ones left
		left := float64(plan.BudgetSec) - (in.Fill.History.Monotonic() - t0)
		if left <= 0 {
			break
		}
		run := in.Fill
		run.History.BudgetSec = &left
		out, ferr := d.FillGap(ctx, fill, run)
		if ferr != nil {
			return outcomes, ferr
		}
		outcomes = append(outcomes, out)
		if out.Cut {
			break
		}
	}
	return outcomes, nil
}
