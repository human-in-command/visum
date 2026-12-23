// The pure rules of one fill of a recorded gap by the history backfill (#824): the window of the fill (its end is
// inclusive, the partition's is not), the verdict of a fill from what its read reported, the candidates kept across
// runs until the planner runs, and how the attempt count moves. The store reads and writes; nothing here touches the
// database or the clock.

package core

import (
	"slices"
	"time"
)

// Stable reasons a fill ends without filling its gap. GapFillCut is not a failure: the fill resumes at the next run.
const (
	GapFillCut              = "cut"
	GapFillSourceUnreadable = "source_unreadable"
	GapFillSourceNotRead    = "source_not_read"
	GapFillWriteErrors      = "write_errors"
	GapFillUnreadable       = "unreadable"
)

// GapFillNothingRead is the reservation of a folder filled without one mail in its window: the gap is closed, but
// nothing shows that nothing was missed.
const GapFillNothingRead = "nothing_read"

// GapFillReservation is what a filled gap is filled with a doubt about, "" when there is none. read and setAside count
// the mails of this run: a resumed fill read the others before.
func GapFillReservation(fill GapFill, read, setAside int) string {
	if fill.Chat || fill.Cursor != "" || read > 0 || setAside > 0 {
		return ""
	}
	return GapFillNothingRead
}

// GapFillMailNotFound is the failure of a fill that read its window and did not find the mail its gap stands for.
const GapFillMailNotFound = "mail_not_found"

// GapMailMissing says the fill of an unreadable mail brought no mail that can be it, so its gap stays open. A gap with
// one instant asks for a mail there; one nothing dates (undatedMail) reads a wider window, whose other mails are known:
// only a new one counts. A resumed fill read the others before.
func GapMailMissing(fill GapFill, read, inserted int) bool {
	if fill.Gap.Reason != GapUnreadableMessage || fill.Cursor != "" {
		return false
	}
	return read == 0 || (undatedMail(fill.Gap) && inserted == 0)
}

// undatedMail says the server gave no date for the mail of the gap: its bounds are those of the pass, not one instant.
func undatedMail(gap RecordedGap) bool {
	return gap.Reason == GapUnreadableMessage && (gap.From == "" || gap.From != gap.To)
}

// SetAsideGaps is the gaps a fill leaves for the mails it could not read, one each, so that the rest of its window is
// filled. A mail nothing dates takes the window of the fill. The fill of an unreadable mail leaves none: it fails, and
// is given up after GapFillMaxAttempts, instead of recording the same gap again.
func SetAsideGaps(fill GapFill, unreadable []CollectionGap) []CollectionGap {
	if fill.Gap.Reason == GapUnreadableMessage {
		return nil
	}
	out := make([]CollectionGap, len(unreadable))
	for i, gap := range unreadable {
		if gap.From == "" {
			gap.From, gap.To = fill.From, fill.To
		}
		out[i] = gap
	}
	return out
}

// GapFillEnd is the exclusive end to give HistoryPartition for a gap whose window ends at to (inclusive, as the
// connectors read it): one second after it, the partition cutting at the second. "" stays "" (no end).
func GapFillEnd(to string) string {
	if to == "" {
		return ""
	}
	at, err := ParseUTC(to)
	if err != nil {
		return to
	}
	return ToUTCISO(at.Add(time.Second))
}

// GapFillReadFacts is what a fill's read reported, the input of GapFillVerdict.
type GapFillReadFacts struct {
	Stopped           bool // the budget or a rate limit stopped the read
	SourcesRead       int  // sources read to their end or resumed
	SourcesFailed     int
	SourcesUnreadable int
	MessageErrors     int // messages a successful page did not write
	Unreadable        int // mails the window could not read: their pages moved the cursor past them
}

// GapFillVerdict says why a fill of a gap is not complete, "" when the read can fill it. A message not written or a
// mail not read wins over everything: its page moved the cursor past it, so the next run must read the window again
// from the top, and the fill is a failure whatever stopped the read. A stopped read is a cut, not a failure; a failure
// is any source that failed or could not be read, or no source read at all.
func GapFillVerdict(f GapFillReadFacts) string {
	switch {
	case f.MessageErrors > 0:
		return GapFillWriteErrors
	case f.Unreadable > 0:
		return GapFillUnreadable
	case f.Stopped:
		return GapFillCut
	case f.SourcesFailed > 0 || f.SourcesUnreadable > 0:
		return GapFillSourceUnreadable
	case f.SourcesRead == 0:
		return GapFillSourceNotRead
	}
	return ""
}

// GapWakeupsPending is the candidates a planning takes: those whose message is still open (open holds the ids of the
// messages that are, the same test as a postponed one) or owner's, and each one answered is marked as such, as a pass
// does, so that the planner does not wake for it. A message that vanished or was closed since its page is dropped.
func GapWakeupsPending(candidates []WakeupMessage, open, answered map[int64]bool) []WakeupMessage {
	out := make([]WakeupMessage, 0, len(candidates))
	for _, m := range candidates {
		if !open[m.ID] {
			continue
		}
		m.Answered = m.Answered || answered[m.ID]
		out = append(out, m)
	}
	return out
}

// GapWakeupsOf is the candidates a gap carries into its planning: the candidates of every run that read its window,
// one per message (a message read again is the same candidate), oldest message first.
func GapWakeupsOf(candidates []WakeupMessage) []WakeupMessage {
	byID := map[int64]WakeupMessage{}
	for _, m := range candidates {
		if _, seen := byID[m.ID]; !seen {
			byID[m.ID] = m
		}
	}
	out := make([]WakeupMessage, 0, len(byID))
	for _, m := range byID {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b WakeupMessage) int { return int(a.ID - b.ID) })
	return out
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

// localWindowClock renders a UTC ISO instant in the given location, minutes precision; an unreadable one is kept as
// it is.
func localWindowClock(iso string, loc *time.Location) string {
	at, err := ParseUTC(iso)
	if err != nil {
		return iso
	}
	return at.In(loc).Format("2006-01-02 15:04")
}
