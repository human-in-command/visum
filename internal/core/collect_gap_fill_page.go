// The pure rules of one fill of a recorded gap by the history backfill (#824): which messages of a fill's window are kept
// (no collection bound, the gap is what the collection did not read), how the attempt count moves, and the detail
// that names the gap in the wake-up it produces, so that the agent knows those messages are late. The store reads and
// writes; nothing here touches the database or the clock.

package core

import "time"

// GapFillPartition keeps the messages of a fill's window and drops the others. There is no collection bound here: the
// messages of a gap are exactly those the collection left out, so a bound would drop them all. Only the planned window
// [From, To] bounds the read; the --days of the run does not.
func GapFillPartition(messages []SourceMessage, fill GapFill) (kept, outside []SourceMessage) {
	kept, outside, _ = HistoryPartition(messages, fill.From, fill.To, "")
	return kept, outside
}

// GapFillNextAttempts is the attempt count a gap carries after a fill of this run. A failed fill adds one; a fill cut
// by the budget, or stopped by a rate limit, does not count. givenUp is set when the count reaches
// GapFillMaxAttempts: the gap is left to a hand fill from then on.
func GapFillNextAttempts(attempts int, failed bool) (next int, givenUp bool) {
	if !failed {
		return attempts, attempts >= GapFillMaxAttempts
	}
	next = attempts + 1
	return next, next >= GapFillMaxAttempts
}

// GapFillDetail names the gap a wake-up comes from: its channel and its window in the local time of the owner, so the
// agent reads the messages as late. loc nil means UTC.
func GapFillDetail(fill GapFill, loc *time.Location, tr *Translator) string {
	if loc == nil {
		loc = time.UTC
	}
	return tr.T("msg.gap_fill.detail", StringParam("channel", fill.Gap.Channel),
		StringParam("from", localWindowClock(fill.From, loc)), StringParam("to", localWindowClock(fill.To, loc)))
}

// localWindowClock renders a UTC ISO instant in the given location, minutes precision; an unreadable one is kept as it is.
func localWindowClock(iso string, loc *time.Location) string {
	at, err := ParseUTC(iso)
	if err != nil {
		return iso
	}
	return at.In(loc).Format("2006-01-02 15:04")
}
