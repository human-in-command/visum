package core

import (
	"slices"
	"time"
)

// Stable reasons a fill ends unfilled; GapFillCut is no failure: it resumes at the next run.
const (
	GapFillCut              = "cut"
	GapFillSourceUnreadable = "source_unreadable"
	GapFillSourceNotRead    = "source_not_read"
	GapFillWriteErrors      = "write_errors"
	GapFillUnreadable       = "unreadable"
)

// A folder filled with no mail in its window: closed, but nothing shows that nothing was missed.
const GapFillNothingRead = "nothing_read"

// The doubt a filled gap is filled with; "" when there is none.
// read and setAside count this run's mails; a resumed fill read the others before.
func GapFillReservation(fill GapFill, read, setAside int) string {
	if fill.Chat || fill.Cursor != "" || read > 0 || setAside > 0 {
		return ""
	}
	return GapFillNothingRead
}

const GapFillMailNotFound = "mail_not_found"

// Reports no new mail that can be the unreadable one, so its gap stays open. An undated gap reads a wider window:
// only a new mail counts.
func GapMailMissing(fill GapFill, read, inserted int) bool {
	if fill.Gap.Reason != GapUnreadableMessage || fill.Cursor != "" {
		return false
	}
	return read == 0 || (undatedMail(fill.Gap) && inserted == 0)
}

func undatedMail(gap RecordedGap) bool {
	return gap.Reason == GapUnreadableMessage && (gap.From == "" || gap.From != gap.To)
}

// The fill of an unreadable mail leaves no gap: it fails and is given up after GapFillMaxAttempts, rather than
// recording the same gap again.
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

// One second after to, the exclusive end HistoryPartition takes; "" stays "" (no end).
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

type GapFillReadFacts struct {
	Stopped           bool
	SourcesRead       int
	SourcesFailed     int
	SourcesUnreadable int
	MessageErrors     int
	Unreadable        int // mails the window could not read: their pages moved the cursor past them
}

// "" when the read can fill the gap. A message not written or a mail not read is a failure whatever stopped the read:
// its page moved the cursor past it, so the next run reads the window again from the top. A stopped read is a cut, not a failure.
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

// Answered candidates are marked so the planner does not wake for them; one closed since its page is dropped.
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

// One per message, oldest first: a message read again is the same candidate.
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

// A fill cut by the budget or a rate limit does not count as an attempt.
func GapFillNextAttempts(attempts int, failed bool) (next int, givenUp bool) {
	if !failed {
		return attempts, attempts >= GapFillMaxAttempts
	}
	next = attempts + 1
	return next, next >= GapFillMaxAttempts
}

// loc nil means UTC.
func GapFillDetail(fill GapFill, loc *time.Location, tr *Translator) string {
	if loc == nil {
		loc = time.UTC
	}
	return tr.T("msg.gap_fill.detail", StringParam("channel", fill.Gap.Channel),
		StringParam("from", localWindowClock(fill.From, loc)), StringParam("to", localWindowClock(fill.To, loc)))
}

// Minutes precision; an unreadable instant is kept as it is.
func localWindowClock(iso string, loc *time.Location) string {
	at, err := ParseUTC(iso)
	if err != nil {
		return iso
	}
	return at.In(loc).Format("2006-01-02 15:04")
}
