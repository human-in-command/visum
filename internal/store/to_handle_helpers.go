//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func (d *DB) fillMessageLists(ctx context.Context, result *ToHandleMessagesResult,
	pairs []TriagePair, opts ToHandleOptions) error {
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	summarize := func(wanted []string) ([]TriageSummaryWithState, error) {
		return d.summarizeStates(ctx, pairs, opts, wanted, limit)
	}
	var err error
	if result.Messages, err = summarize(core.TriageVisibleStates); err != nil {
		return err
	}
	if result.Confirm, err = summarize([]string{core.StateToConfirm}); err != nil {
		return err
	}
	if result.ToRead, err = summarize([]string{core.StateToRead}); err != nil {
		return err
	}
	if !opts.All {
		return nil
	}
	if result.Informational, err = summarize([]string{core.StateInformational}); err != nil {
		return err
	}
	result.Handled, err = summarize([]string{core.StateHandledByOwner, core.StateHandledAuto})
	return err
}

func (d *DB) summarizeStates(ctx context.Context, pairs []TriagePair, opts ToHandleOptions,
	wanted []string, limit int) ([]TriageSummaryWithState, error) {
	chosen := []TriagePair{}
	for _, pair := range pairs {
		if containsString(wanted, pair.State.State) {
			chosen = append(chosen, pair)
		}
	}
	sortTriageByUrgency(chosen)
	if len(chosen) > limit {
		chosen = chosen[:limit]
	}
	rows := make([]TriageRow, len(chosen))
	for i, pair := range chosen {
		rows[i] = pair.Message
	}
	summaries, err := d.TriageSummaries(ctx, rows, TriageSummaryOptions{
		NowISO: opts.NowISO, DefaultMark: opts.DefaultMark,
		Location: opts.Location, Translator: opts.Translator,
	})
	if err != nil {
		return nil, err
	}
	out := make([]TriageSummaryWithState, 0, len(chosen))
	for i, pair := range chosen {
		out = append(out, TriageSummaryWithState{
			Summary: summaries[i], State: pair.State.State,
			Cause: pair.State.Cause, CoveredBy: pair.State.CoveredBy,
		})
	}
	return out, nil
}

func (d *DB) fillMessageSide(ctx context.Context, result *ToHandleMessagesResult,
	opts ToHandleOptions, label string) error {
	isPremier := label != "" && opts.Schedule != nil && label == opts.Schedule.FirstCheckpoint()
	return d.readConn(ctx, func(c *sql.Conn) error {
		suites, err := suitesVue(ctx, c, opts.NowISO, opts.Location, ruleTranslator(opts.Translator), opts.Space)
		if err != nil {
			return err
		}
		result.Suites = suites
		deferred, err := deferredQualifications(ctx, c, opts.Translator)
		if err != nil {
			return err
		}
		result.Deferred = deferred
		if label == "" || isPremier {
			closed, err := closedNoReplyVue(ctx, c, opts.NowISO, opts.Location, ruleTranslator(opts.Translator), opts.Space)
			if err != nil {
				return err
			}
			result.ClosedNoReply = closed
		}
		return nil
	})
}

func (d *DB) messagesCheckpointExtras(ctx context.Context, pairs []TriagePair,
	opts ToHandleOptions, label string) (*CheckpointExtras, error) {
	var channels map[int64]ChannelRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		channels, err = channelRows(ctx, c)
		return err
	})
	if err != nil {
		return nil, err
	}
	return d.checkpointExtras(ctx, pairs, opts, label, channels)
}

type checkpointReads struct {
	sinceChosen []TriagePair
	signaled    map[int64]*SignaledWakeup
	dueRows     []TriageRow
}

func (d *DB) readCheckpointBlocks(ctx context.Context, c *sql.Conn, extras *CheckpointExtras,
	pairs []TriagePair, opts ToHandleOptions, label string, now time.Time) (checkpointReads, error) {
	var reads checkpointReads
	borne, first, err := d.checkpointBound(ctx, c, now, opts.Location)
	if err != nil {
		return reads, err
	}
	extras.Since.SinceLocal = textValue(localPtr(borne, opts.Location))
	reads.sinceChosen, reads.signaled, err = d.sinceChosenPairs(ctx, c, pairs, opts.Limit, borne, first)
	if err != nil {
		return reads, err
	}
	if extras.Muted, err = d.mutedSince(ctx, c, pairs, borne, first); err != nil {
		return reads, err
	}
	agenda, err := shownTodayAgenda(ctx, c, now, opts.Location, opts.Space)
	if err != nil {
		return reads, err
	}
	extras.TodayAgenda = agenda
	reading, err := readingBlock(ctx, c, pairs, opts, label)
	if err != nil {
		return reads, err
	}
	extras.Reading = reading
	reads.dueRows, err = dueTriageRows(ctx, c, d, opts)
	if err != nil {
		return reads, err
	}
	return reads, d.readCheckpointAutonomy(ctx, c, extras, opts)
}

func (d *DB) readCheckpointAutonomy(ctx context.Context, c *sql.Conn, extras *CheckpointExtras,
	opts ToHandleOptions) error {
	proposed, err := d.proposedMandates(ctx, c)
	if err != nil {
		return err
	}
	extras.ProposedMandates = proposed
	holders, err := cursorHoldersOnConn(ctx, c)
	if err != nil {
		return err
	}
	reports, err := autoReports(ctx, c, opts.Location, opts.Space,
		func(rows []map[string]any) []map[string]any { return d.pathDeliveries(rows, holders) })
	if err != nil {
		return err
	}
	extras.AutoReports = reports
	return nil
}

func (d *DB) fillCheckpointSummaries(ctx context.Context, extras *CheckpointExtras,
	reads checkpointReads, opts ToHandleOptions) error {
	summaryOpts := TriageSummaryOptions{
		NowISO: opts.NowISO, DefaultMark: opts.DefaultMark, Location: opts.Location, Translator: opts.Translator,
	}
	sinceRows := make([]TriageRow, len(reads.sinceChosen))
	for i, pair := range reads.sinceChosen {
		sinceRows[i] = pair.Message
	}
	sinceSummaries, err := d.TriageSummaries(ctx, sinceRows, summaryOpts)
	if err != nil {
		return err
	}
	addArrivals(&extras.Since, reads, sinceSummaries)
	dues, err := d.TriageSummaries(ctx, reads.dueRows, summaryOpts)
	if err != nil {
		return err
	}
	extras.DueRetries = dues
	return nil
}

func addArrivals(since *SinceCheckpoint, reads checkpointReads, summaries []TriageSummary) {
	since.Messages = []ArrivalEntry{}
	for i, pair := range reads.sinceChosen {
		entry := ArrivalEntry{
			Summary: summaries[i], State: pair.State.State,
			Cause: pair.State.Cause, CoveredBy: pair.State.CoveredBy,
		}
		if signal, ok := reads.signaled[pair.Message.ID]; ok && signal != nil {
			entry.AlreadySignaled = true
			entry.Signaled = signal
			since.Already++
		} else {
			since.Never++
		}
		since.Messages = append(since.Messages, entry)
	}
}
