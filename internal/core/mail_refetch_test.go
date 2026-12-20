// Pure tests of the refetch walks (issues #70 and #27): the selections, and the loops themselves —
// the pace between two reads, the one retry a 429 earns after the delay the provider asked for,
// the stop after a second 429, the stale id counted as missing, the stop after five failures in a
// row, and the classes the source gives (primary, other, none). No database, no network, no clock.

package core

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// sleepLog records the delays a walk asked for.
type sleepLog struct{ delays []time.Duration }

func (s *sleepLog) sleep(d time.Duration) { s.delays = append(s.delays, d) }

// err429 is a connector 429 with the delay the provider asked for.
func err429(retryAfter float64) error {
	return &ConnectorError{Reason: "throttled", Status: 429, RetryAfter: &retryAfter}
}

// errStatus is a connector failure with an HTTP status.
func errStatus(status int) error {
	return &ConnectorError{Reason: fmt.Sprintf("status %d", status), Status: status}
}

// bodyLines builds numbered body lines with one received instant each.
func bodyLines(n int) []RefetchBodyLine {
	lines := make([]RefetchBodyLine, n)
	for i := range lines {
		lines[i] = RefetchBodyLine{ID: int64(i + 1), Ref: fmt.Sprintf("ref-%d", i+1),
			ReceivedAt: fmt.Sprintf("2026-01-%02dT00:00:00Z", i+1), Body: "one line"}
	}
	return lines
}

func TestSelectRefetchBodies(t *testing.T) {
	lines := []RefetchBodyLine{
		{ID: 1, Ref: "a", ReceivedAt: "2026-01-01T00:00:00Z", Body: "kept"},
		{ID: 2, Ref: "", ReceivedAt: "2026-01-02T00:00:00Z", Body: "no remote id"},
		{ID: 3, Ref: "c", ReceivedAt: "2026-01-03T00:00:00Z", Body: "   "},
		{ID: 4, Ref: "d", ReceivedAt: "2026-01-04T00:00:00Z", Body: "two\nlines"},
		{ID: 5, Ref: "e", ReceivedAt: "2026-01-05T00:00:00Z", Body: strings.Repeat("x", RefetchBodyMax)},
		{ID: 6, Ref: "f", ReceivedAt: "2025-12-31T00:00:00Z", Body: "before the since"},
	}
	chosen := SelectRefetchBodies(lines, "2026-01-01T00:00:00Z", 0)
	if len(chosen) != 1 || chosen[0].ID != 1 {
		t.Fatalf("only the line with a remote id, a body and a date on or after since: %+v", chosen)
	}
	limited := SelectRefetchBodies(bodyLines(3), "", 2)
	if len(limited) != 2 || limited[0].ID != 3 || limited[1].ID != 2 {
		t.Fatalf("limit keeps the most recent first: %+v", limited)
	}
}

func TestSelectRefetchClasses(t *testing.T) {
	lines := []RefetchClassLine{
		{ID: 1, Ref: "a", ReceivedAt: "2026-01-01T00:00:00Z"},
		{ID: 2, Ref: "", ReceivedAt: "2026-01-02T00:00:00Z"},
		{ID: 3, Ref: "c", ReceivedAt: "2025-12-31T00:00:00Z"},
	}
	chosen := SelectRefetchClasses(lines, "2026-01-01T00:00:00Z", 0)
	if len(chosen) != 1 || chosen[0].ID != 1 {
		t.Fatalf("only the known ids on or after since: %+v", chosen)
	}
	ordered := SelectRefetchClasses(bodyLinesAsClasses(3), "", 0)
	if ordered[0].ID != 3 || ordered[1].ID != 2 || ordered[2].ID != 1 {
		t.Fatalf("the most recent first: %+v", ordered)
	}
}

// bodyLinesAsClasses turns body lines into class lines.
func bodyLinesAsClasses(n int) []RefetchClassLine {
	lines := bodyLines(n)
	out := make([]RefetchClassLine, n)
	for i, line := range lines {
		out[i] = RefetchClassLine{ID: line.ID, Ref: line.Ref, ReceivedAt: line.ReceivedAt}
	}
	return out
}

func TestWalkRefetchBodiesDecisions(t *testing.T) {
	lines := []RefetchBodyLine{
		{ID: 1, Ref: "a", Body: "flat"},
		{ID: 2, Ref: "b", Body: "same"},
		{ID: 3, Ref: "c", Body: "flat2"},
	}
	reads := map[string]string{"a": "re\nbuilt", "b": "same", "c": "changed at the source"}
	decisions := map[string]string{"flat": RefetchRewritten, "same": RefetchUnchanged}
	var batches [][]RefetchBodyBatch
	tally := RefetchTally{}
	WalkRefetchBodies(lines,
		func(ref string) (string, error) { return reads[ref], nil },
		func(stored, body string) (string, string) {
			if decision, ok := decisions[stored]; ok {
				return decision, body
			}
			return "modified", body
		},
		&tally, func(batch []RefetchBodyBatch) { batches = append(batches, batch) }, (&sleepLog{}).sleep)
	if tally.Rewritten != 1 || tally.Unchanged != 1 || tally.ModifiedAtSource != 1 {
		t.Fatalf("counts: %+v", tally)
	}
	if len(tally.ModifiedIDs) != 1 || tally.ModifiedIDs[0] != 3 {
		t.Fatalf("modified ids: %+v", tally.ModifiedIDs)
	}
	if len(batches) != 1 || len(batches[0]) != 1 || batches[0][0].ID != 1 ||
		batches[0][0].Body != "re\nbuilt" || batches[0][0].Previous != "flat" {
		t.Fatalf("batches: %+v", batches)
	}
	if tally.Stop != "" {
		t.Fatalf("a full pass stops nothing: %q", tally.Stop)
	}
}

func TestWalkRefetchBodiesPaceAndBatches(t *testing.T) {
	lines := bodyLines(RefetchBatchSize + 1)
	var batches [][]RefetchBodyBatch
	sleeps := sleepLog{}
	tally := RefetchTally{}
	WalkRefetchBodies(lines, func(string) (string, error) { return "body", nil },
		func(string, string) (string, string) { return RefetchRewritten, "body" },
		&tally, func(batch []RefetchBodyBatch) { batches = append(batches, batch) }, sleeps.sleep)
	if len(batches) != 2 || len(batches[0]) != RefetchBatchSize || len(batches[1]) != 1 {
		t.Fatalf("one batch per %d rows: %d batches", RefetchBatchSize, len(batches))
	}
	if len(sleeps.delays) != RefetchBatchSize || sleeps.delays[0] != RefetchPause {
		t.Fatalf("a pause between two reads, none before the first: %+v", sleeps.delays)
	}
}

func TestWalkRefetchBodies429(t *testing.T) {
	lines := bodyLines(1)
	sleeps := sleepLog{}
	tally := RefetchTally{}
	calls := 0
	WalkRefetchBodies(lines,
		func(string) (string, error) {
			calls++
			if calls == 1 {
				return "", err429(7)
			}
			return "read again", nil
		},
		func(string, string) (string, string) { return RefetchUnchanged, "" },
		&tally, func([]RefetchBodyBatch) {}, sleeps.sleep)
	if calls != 2 || tally.Unchanged != 1 {
		t.Fatalf("one retry after the asked delay: %d calls, %+v", calls, tally)
	}
	if len(sleeps.delays) != 2 || sleeps.delays[0] != RefetchPause429 || sleeps.delays[1] != RefetchPause {
		t.Fatalf("the floor delay after a 429, then the pace again: %+v", sleeps.delays)
	}
}

func TestWalkRefetchBodies429Floor(t *testing.T) {
	lines := bodyLines(1)
	sleeps := sleepLog{}
	tally := RefetchTally{}
	calls := 0
	WalkRefetchBodies(lines,
		func(string) (string, error) {
			calls++
			if calls == 1 {
				return "", err429(120)
			}
			return "", nil
		},
		func(string, string) (string, string) { return RefetchUnchanged, "" },
		&tally, func([]RefetchBodyBatch) {}, sleeps.sleep)
	if sleeps.delays[0] != 120*time.Second {
		t.Fatalf("a longer asked delay is honored: %+v", sleeps.delays)
	}
}

func TestWalkRefetchBodiesSecond429Stops(t *testing.T) {
	lines := bodyLines(2)
	sleeps := sleepLog{}
	tally := RefetchTally{}
	calls := 0
	WalkRefetchBodies(lines,
		func(string) (string, error) {
			calls++
			return "", err429(0)
		},
		func(string, string) (string, string) { return RefetchUnchanged, "" },
		&tally, func([]RefetchBodyBatch) {}, sleeps.sleep)
	if calls != 2 || tally.Stop != RefetchStop429 {
		t.Fatalf("the second 429 of a pass stops it: %d calls, stop %q", calls, tally.Stop)
	}
	if tally.Errors != 0 || tally.Missing != 0 {
		t.Fatalf("a 429 counts as no error and no missing row: %+v", tally)
	}
	if RefetchRemaining(2, RefetchTallySeen(tally)) != 2 {
		t.Fatalf("a stopped 429 read counts nothing done: %+v", tally)
	}
}

func TestWalkRefetchBodiesStaleID(t *testing.T) {
	lines := bodyLines(1)
	tally := RefetchTally{}
	WalkRefetchBodies(lines,
		func(string) (string, error) {
			return "", &ConnectorError{Reason: "moved", StaleReference: true}
		},
		func(string, string) (string, string) { return RefetchUnchanged, "" },
		&tally, func([]RefetchBodyBatch) {}, (&sleepLog{}).sleep)
	if tally.Missing != 1 || len(tally.MissingIDs) != 1 || tally.MissingIDs[0] != 1 ||
		tally.Errors != 0 || tally.Stop != "" {
		t.Fatalf("a stale id is a missing row, never an error: %+v", tally)
	}
}

func TestWalkRefetchBodiesFailuresStop(t *testing.T) {
	lines := bodyLines(RefetchMaxFailures + 3)
	tally := RefetchTally{}
	calls := 0
	WalkRefetchBodies(lines,
		func(string) (string, error) {
			calls++
			if calls == 3 {
				return "read again", nil // the streak starts over
			}
			return "", errStatus(0)
		},
		func(string, string) (string, string) { return RefetchUnchanged, "" },
		&tally, func([]RefetchBodyBatch) {}, (&sleepLog{}).sleep)
	if calls != RefetchMaxFailures+3 {
		t.Fatalf("a success breaks the streak, then %d failures stop the pass: %d calls",
			RefetchMaxFailures, calls)
	}
	if tally.Stop != RefetchStopErrors || tally.Errors != RefetchMaxFailures+2 {
		t.Fatalf("the stop after %d failures IN A ROW, and every failure counted: %+v",
			RefetchMaxFailures, tally)
	}
	if len(tally.Failures) != RefetchMaxFailures+2 || tally.Failures[0].Status != 0 {
		t.Fatalf("each failure is counted without a status: %+v", tally.Failures)
	}
}

func TestWalkRefetchBodiesFailureStatus(t *testing.T) {
	lines := bodyLines(1)
	tally := RefetchTally{}
	WalkRefetchBodies(lines,
		func(string) (string, error) { return "", errStatus(503) },
		func(string, string) (string, string) { return RefetchUnchanged, "" },
		&tally, func([]RefetchBodyBatch) {}, (&sleepLog{}).sleep)
	if len(tally.Failures) != 1 || tally.Failures[0].Status != 503 {
		t.Fatalf("the HTTP status of a failure is kept: %+v", tally.Failures)
	}
}

func TestWalkRefetchBodiesOtherError(t *testing.T) {
	lines := bodyLines(1)
	tally := RefetchTally{}
	WalkRefetchBodies(lines,
		func(string) (string, error) { return "", errors.New("no connector shape") },
		func(string, string) (string, string) { return RefetchUnchanged, "" },
		&tally, func([]RefetchBodyBatch) {}, (&sleepLog{}).sleep)
	if tally.Errors != 1 || len(tally.Failures) != 1 || tally.Failures[0].Status != 0 {
		t.Fatalf("an error without the connector shape is a status-less failure: %+v", tally)
	}
}

func TestWalkRefetchClasses(t *testing.T) {
	lines := bodyLinesAsClasses(3)
	classes := map[string]string{"ref-1": SourceClassPrimary, "ref-2": SourceClassOther, "ref-3": ""}
	var batches [][]RefetchClassBatch
	tally := WalkRefetchClasses(lines,
		func(ref string) (string, error) { return classes[ref], nil },
		func(batch []RefetchClassBatch) { batches = append(batches, batch) }, (&sleepLog{}).sleep)
	if tally.Filled != 2 || tally.NoClass != 1 || tally.ByClass[SourceClassPrimary] != 1 ||
		tally.ByClass[SourceClassOther] != 1 {
		t.Fatalf("counts per class: %+v", tally)
	}
	if len(batches) != 1 || len(batches[0]) != 2 {
		t.Fatalf("only the classified rows are written: %+v", batches)
	}
	if batches[0][0].Class != SourceClassPrimary || batches[0][0].ID != 1 ||
		batches[0][1].Class != SourceClassOther || batches[0][1].ID != 2 {
		t.Fatalf("each written row holds its class: %+v", batches)
	}
	if RefetchRemaining(3, tally.Filled+tally.NoClass+tally.Missing+tally.Errors) != 0 {
		t.Fatalf("a full pass leaves nothing: %+v", tally)
	}
}

func TestWalkRefetchClassesStop(t *testing.T) {
	lines := bodyLinesAsClasses(3)
	calls := 0
	tally := WalkRefetchClasses(lines,
		func(string) (string, error) {
			calls++
			return "", err429(0)
		},
		func([]RefetchClassBatch) {}, (&sleepLog{}).sleep)
	if calls != 2 || tally.Stop != RefetchStop429 {
		t.Fatalf("the class walk stops like the body walk: %d calls, stop %q", calls, tally.Stop)
	}
	if RefetchRemaining(3, tally.Filled+tally.NoClass+tally.Missing+tally.Errors) != 3 {
		t.Fatalf("the unread rows stay: %+v", tally)
	}
}
