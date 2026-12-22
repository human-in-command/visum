// Pure tests of the mail-fields refetch (visum#816): the selection bounds and the walk, on fictional refs.
package core

import (
	"errors"
	"testing"
	"time"
)

func fieldLines(n int) []RefetchMailLine {
	out := make([]RefetchMailLine, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, RefetchMailLine{ID: int64(i), Ref: "fixture-" + string(rune('a'+i-1)),
			ReceivedAt: "2026-01-0" + string(rune('0'+i)) + "T08:00:00Z"})
	}
	return out
}

func TestSelectRefetchMailFieldsNewestFirstWithBounds(t *testing.T) {
	lines := []RefetchMailLine{
		{ID: 1, Ref: "r1", ReceivedAt: "2026-01-01T00:00:00Z"},
		{ID: 2, Ref: "r2", ReceivedAt: "2026-03-01T00:00:00Z"},
		{ID: 3, Ref: "", ReceivedAt: "2026-04-01T00:00:00Z"},
		{ID: 4, Ref: "r4", ReceivedAt: "2026-02-01T00:00:00Z"},
	}
	got := SelectRefetchMailFields(lines, "2026-01-15T00:00:00Z", 0)
	if len(got) != 2 || got[0].ID != 2 || got[1].ID != 4 {
		t.Fatalf("since and empty ref: %+v", got)
	}
	// the empty ref is dropped before the limit: the newest kept mail is #2
	if limited := SelectRefetchMailFields(lines, "", 1); len(limited) != 1 || limited[0].ID != 2 {
		t.Fatalf("limit 1: %+v", limited)
	}
}

func TestWalkRefetchMailFieldsFillsGoneAndRefused(t *testing.T) {
	chosen := fieldLines(3)
	reads := map[string]error{
		"fixture-b": &ConnectorError{Code: CodeExternal, Status: 404, StaleReference: true},
		"fixture-c": &ConnectorError{Code: CodeExternal, Status: 500},
	}
	var written []RefetchMailBatch
	var tally RefetchMailTally
	WalkRefetchMailFields(chosen,
		func(ref string) (*SourceMailFacts, error) {
			if err := reads[ref]; err != nil {
				return nil, err
			}
			return &SourceMailFacts{Kind: MailKindOrdinary}, nil
		},
		&tally,
		func(batch []RefetchMailBatch) { written = append(written, batch...) },
		func(time.Duration) {}, nil)
	if tally.Filled != 1 || tally.Gone != 1 || tally.Refused != 1 || RefetchMailSeen(tally) != 3 {
		t.Fatalf("tally: %+v", tally)
	}
	if len(written) != 2 || written[1].Facts != nil || written[0].Facts == nil {
		t.Fatalf("written batch: %+v", written)
	}
	if len(tally.Failures) != 1 || tally.Failures[0].Status != 500 {
		t.Fatalf("failures: %+v", tally.Failures)
	}
}

func TestWalkRefetchMailFieldsStopsOnFailuresInARow(t *testing.T) {
	chosen := fieldLines(7)
	var tally RefetchMailTally
	WalkRefetchMailFields(chosen,
		func(string) (*SourceMailFacts, error) { return nil, errors.New("network down") },
		&tally, func([]RefetchMailBatch) {}, func(time.Duration) {}, nil)
	if tally.Stop != RefetchStopErrors || tally.Refused != RefetchMaxFailures {
		t.Fatalf("stop after %d failures: %+v", tally.Refused, tally)
	}
}

func TestWalkRefetchMailFieldsStopsWhenTheBudgetIsSpent(t *testing.T) {
	chosen := fieldLines(4)
	reads := 0
	var tally RefetchMailTally
	budgetLeft := 2
	WalkRefetchMailFields(chosen,
		func(string) (*SourceMailFacts, error) { reads++; return &SourceMailFacts{}, nil },
		&tally, func([]RefetchMailBatch) {}, func(time.Duration) {},
		func() bool {
			if budgetLeft == 0 {
				return true
			}
			budgetLeft--
			return false
		})
	if reads != 2 || tally.Stop != RefetchStopBudget || RefetchMailSeen(tally) != 2 {
		t.Fatalf("reads %d, tally %+v", reads, tally)
	}
}
