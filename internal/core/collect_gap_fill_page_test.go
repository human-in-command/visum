package core

import (
	"strings"
	"testing"
	"time"
)

func gapFillWindow() GapFill {
	return GapFill{Gap: RecordedGap{Channel: "chat-a"}, From: "2026-03-01T00:00:00Z", To: "2026-03-05T00:00:00Z"}
}

func TestGapFillPartitionKeepsTheWindowEvenAfterACollectionBound(t *testing.T) {
	// the collection already covers everything from 2026-03-04: a bound there would drop the gap's last day
	messages := []SourceMessage{
		{Ref: "inside-before-collection", ReceivedAt: "2026-03-02T10:00:00Z"},
		{Ref: "inside-after-collection", ReceivedAt: "2026-03-04T09:00:00Z"},
		{Ref: "before-window", ReceivedAt: "2026-02-28T23:00:00Z"},
		{Ref: "at-end-of-window", ReceivedAt: "2026-03-05T00:00:00Z"},
	}
	kept, outside := GapFillPartition(messages, gapFillWindow())
	if len(kept) != 2 || kept[0].Ref != "inside-before-collection" || kept[1].Ref != "inside-after-collection" {
		t.Fatalf("kept = %+v, want the two messages of the window, the one after the collection bound too", kept)
	}
	if len(outside) != 2 || outside[0].Ref != "before-window" || outside[1].Ref != "at-end-of-window" {
		t.Fatalf("outside = %+v, want the two messages outside [From, To)", outside)
	}
}

func TestGapFillPartitionIsBoundedByThePlannedWindowNotByDays(t *testing.T) {
	// a message of 3 days ago is inside any --days of 7, and outside the gap window: only the planned window counts
	recent := SourceMessage{Ref: "recent", ReceivedAt: "2026-03-07T08:00:00Z"}
	kept, outside := GapFillPartition([]SourceMessage{recent}, gapFillWindow())
	if len(kept) != 0 || len(outside) != 1 {
		t.Fatalf("kept = %+v, outside = %+v: a message after the gap window must be dropped", kept, outside)
	}
}

func TestGapFillNextAttemptsGivesUpAtTheLimit(t *testing.T) {
	cases := []struct {
		attempts int
		failed   bool
		next     int
		givenUp  bool
	}{
		{0, true, 1, false},
		{1, true, 2, false},
		{2, true, 3, true}, // the third failed attempt gives the gap up
		{1, false, 1, false},
		{3, false, 3, true},
	}
	for _, c := range cases {
		next, givenUp := GapFillNextAttempts(c.attempts, c.failed)
		if next != c.next || givenUp != c.givenUp {
			t.Errorf("GapFillNextAttempts(%d, %v) = %d, %v; want %d, %v",
				c.attempts, c.failed, next, givenUp, c.next, c.givenUp)
		}
	}
}

func TestGapFillDetailNamesTheChannelAndTheLocalWindow(t *testing.T) {
	tr := mustTranslator(t, "en")
	paris := time.FixedZone("UTC+1", 3600)
	detail := GapFillDetail(gapFillWindow(), paris, tr)
	for _, want := range []string{"chat-a", "2026-03-01 01:00", "2026-03-05 01:00"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail %q does not name %q", detail, want)
		}
	}
}
