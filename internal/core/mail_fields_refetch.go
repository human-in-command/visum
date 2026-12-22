// The pure core of `message refetch-mail-fields` (visum#816): which stored mails a backfill visits, and the walk
// that rereads them at the source, one at a time, paced, within an optional time budget. A mail the source no
// longer names is counted as gone and marked, so that it is never retried. The walk holds no database and no
// clock: reading, writing, sleeping and the budget are injected, which is what the tests replace.

package core

import (
	"sort"
	"time"
)

// RefetchStopBudget is the stop token of a pass that ran out of its time budget, printed as the internal token.
const RefetchStopBudget = "budget"

// RefetchMailLine is one stored mail a mail-fields refetch may visit.
type RefetchMailLine struct {
	ID         int64
	Ref        string
	ReceivedAt string
}

// RefetchMailBatch is one mail to write: the typed fields read at the source, or nil when the source no longer
// has the mail (the row is then marked, its fields left as they are).
type RefetchMailBatch struct {
	ID    int64
	Facts *SourceMailFacts
}

// RefetchMailTally is the counters of a mail-fields pass: rows filled, mails gone at the source, reads refused.
type RefetchMailTally struct {
	Filled   int
	Gone     int
	Refused  int
	Failures []RefetchFailure
	Stop     string // "", until a pass stops itself
}

// RefetchMailSeen is the rows a pass finished with, the difference the `remaining` count is made of.
func RefetchMailSeen(t RefetchMailTally) int {
	return t.Filled + t.Gone + t.Refused
}

// SelectRefetchMailFields is the selection of the mail-fields refetch (pure): a known remote id and, when since is
// set, a receipt on or after it. The most recent first, at most limit (0: no limit). The caller's query reads only
// the mails with no typed row or with one from an older parser, not yet marked gone.
func SelectRefetchMailFields(lines []RefetchMailLine, since string, limit int) []RefetchMailLine {
	chosen := make([]RefetchMailLine, 0, len(lines))
	for _, line := range lines {
		if line.Ref == "" || (since != "" && line.ReceivedAt < since) {
			continue
		}
		chosen = append(chosen, line)
	}
	sort.SliceStable(chosen, func(i, j int) bool {
		if chosen[i].ReceivedAt != chosen[j].ReceivedAt {
			return chosen[i].ReceivedAt > chosen[j].ReceivedAt
		}
		return chosen[i].ID > chosen[j].ID
	})
	if limit > 0 && len(chosen) > limit {
		chosen = chosen[:limit]
	}
	return chosen
}

// take counts the outcome of one read: the entry to write when the mail was filled or is gone, done false when the
// read was refused.
func (t *RefetchMailTally) take(id int64, facts *SourceMailFacts, err error) (entry RefetchMailBatch, done bool) {
	if err == nil && facts == nil {
		err = &ConnectorError{Code: CodeExternal, Reason: "no typed mail fields"}
	}
	switch status, _, stale := refetchErrorShape(err); {
	case err == nil:
		t.Filled++
		return RefetchMailBatch{ID: id, Facts: facts}, true
	case stale:
		t.Gone++
		return RefetchMailBatch{ID: id}, true
	default:
		t.Refused++
		t.Failures = append(t.Failures, RefetchFailure{ID: id, Status: status})
		return RefetchMailBatch{}, false
	}
}

// WalkRefetchMailFields rereads each chosen mail at the source: read returns its typed fields (a stale reference is
// a gone mail; any other failure is refused, and RefetchMaxFailures in a row stop the pass). Batches of
// RefetchBatchSize go to write, which the caller makes durable. The pass stops when expired reports the budget
// spent, checked before each read: the rows not reached stay for the next run. sleep paces the reads.
func WalkRefetchMailFields(chosen []RefetchMailLine,
	read func(ref string) (*SourceMailFacts, error),
	tally *RefetchMailTally,
	write func(batch []RefetchMailBatch),
	sleep func(time.Duration),
	expired func() bool) {
	failuresInRow, reads := 0, 0
	for start := 0; start < len(chosen); start += RefetchBatchSize {
		end := min(start+RefetchBatchSize, len(chosen))
		batch := []RefetchMailBatch{}
		for _, line := range chosen[start:end] {
			if tally.Stop != "" {
				break
			}
			if expired != nil && expired() {
				tally.Stop = RefetchStopBudget
				break
			}
			if reads > 0 {
				sleep(RefetchPause)
			}
			reads++
			facts, err := read(line.Ref)
			entry, done := tally.take(line.ID, facts, err)
			if done {
				batch = append(batch, entry)
				failuresInRow = 0
				continue
			}
			failuresInRow++
			if failuresInRow >= RefetchMaxFailures {
				tally.Stop = RefetchStopErrors
			}
		}
		if len(batch) > 0 {
			write(batch)
		}
		if tally.Stop != "" {
			break
		}
	}
}
