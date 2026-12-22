package core

import (
	"strings"
	"testing"
	"time"
)

func gapFillWindow() GapFill {
	return GapFill{Gap: RecordedGap{Channel: "chat-a"}, From: "2026-03-01T00:00:00Z", To: "2026-03-05T00:00:00Z"}
}

// fillPartition is the partition a gap fill's page gets: HistoryPartition over the window with the exclusive end
// GapFillEnd gives, and no collection bound.
func fillPartition(messages []SourceMessage, fill GapFill) (kept, outside []SourceMessage) {
	kept, outside, _ = HistoryPartition(messages, fill.From, GapFillEnd(fill.To), "")
	return kept, outside
}

func TestGapFillWindowEndIsInclusive(t *testing.T) {
	messages := []SourceMessage{
		{Ref: "at-start", ReceivedAt: "2026-03-01T00:00:00Z"},
		{Ref: "at-end", ReceivedAt: "2026-03-05T00:00:00Z"},
		{Ref: "sub-second-at-end", ReceivedAt: "2026-03-05T00:00:00.500Z"},
		{Ref: "one-second-after", ReceivedAt: "2026-03-05T00:00:01Z"},
		{Ref: "before-start", ReceivedAt: "2026-02-28T23:59:59Z"},
	}
	kept, outside := fillPartition(messages, gapFillWindow())
	want := []string{"at-start", "at-end", "sub-second-at-end"}
	if len(kept) != len(want) {
		t.Fatalf("kept = %+v, want %v", kept, want)
	}
	for i, ref := range want {
		if kept[i].Ref != ref {
			t.Errorf("kept[%d] = %q, want %q", i, kept[i].Ref, ref)
		}
	}
	if len(outside) != 2 {
		t.Errorf("outside = %+v, want the two messages beyond [From, To]", outside)
	}
}

func TestGapFillEndOfNoBoundIsNoBound(t *testing.T) {
	if got := GapFillEnd(""); got != "" {
		t.Errorf("GapFillEnd(\"\") = %q, want \"\"", got)
	}
}

func TestGapFillPartitionIgnoresTheCollectionBound(t *testing.T) {
	// the collection covers everything from 2026-03-04: the gap's last day is still the fill's to keep
	messages := []SourceMessage{{Ref: "after-collection", ReceivedAt: "2026-03-04T09:00:00Z"}}
	kept, _, left := HistoryPartition(messages, gapFillWindow().From, GapFillEnd(gapFillWindow().To), "")
	if len(kept) != 1 || len(left) != 0 {
		t.Fatalf("kept = %+v, left = %+v: a gap fill keeps what the collection left out", kept, left)
	}
}

func TestGapWakeupsAccumulateAcrossRuns(t *testing.T) {
	// run 1 read messages 3 and 1 before a cut; run 2 re-reads 3 and reads 2: the planner gets each message once
	run1 := []WakeupMessage{{ID: 3}, {ID: 1}}
	run2 := []WakeupMessage{{ID: 3}, {ID: 2}}
	got := GapWakeupsOf(append(append([]WakeupMessage{}, run1...), run2...))
	if len(got) != 3 {
		t.Fatalf("GapWakeupsOf = %+v, want three distinct candidates", got)
	}
	for i, id := range []int64{1, 2, 3} {
		if got[i].ID != id {
			t.Errorf("candidate %d = %d, want %d", i, got[i].ID, id)
		}
	}
	if len(GapWakeupsOf(nil)) != 0 {
		t.Errorf("no candidates must give none")
	}
}

func TestGapFillVerdict(t *testing.T) {
	cases := []struct {
		name  string
		facts GapFillReadFacts
		want  string
	}{
		{"complete", GapFillReadFacts{SourcesRead: 1}, ""},
		{"budget cut", GapFillReadFacts{Stopped: true, SourcesRead: 1}, GapFillCut},
		{"cut wins over failures", GapFillReadFacts{Stopped: true, SourcesFailed: 1}, GapFillCut},
		{"source failed", GapFillReadFacts{SourcesRead: 1, SourcesFailed: 1}, GapFillSourceUnreadable},
		{"source unreadable", GapFillReadFacts{SourcesUnreadable: 1}, GapFillSourceUnreadable},
		{"no source read", GapFillReadFacts{}, GapFillSourceNotRead},
		{"message not written", GapFillReadFacts{SourcesRead: 1, MessageErrors: 1}, GapFillWriteErrors},
		{"message not written wins over a cut", GapFillReadFacts{Stopped: true, SourcesRead: 1, MessageErrors: 1}, GapFillWriteErrors},
		{"message not written wins over a failed source", GapFillReadFacts{SourcesFailed: 1, MessageErrors: 2}, GapFillWriteErrors},
		{"mail unreadable", GapFillReadFacts{SourcesRead: 1, Unreadable: 1}, GapFillUnreadable},
		{"mail unreadable wins over a cut", GapFillReadFacts{Stopped: true, SourcesRead: 1, Unreadable: 1}, GapFillUnreadable},
		{"write error wins over a mail unreadable", GapFillReadFacts{SourcesRead: 1, Unreadable: 1, MessageErrors: 1}, GapFillWriteErrors},
	}
	for _, c := range cases {
		if got := GapFillVerdict(c.facts); got != c.want {
			t.Errorf("%s: GapFillVerdict = %q, want %q", c.name, got, c.want)
		}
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
		{2, true, 3, true},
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

func TestGapWakeupsPendingKeepsOpenMessagesAndMarksAnswered(t *testing.T) {
	candidates := []WakeupMessage{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}
	open := map[int64]bool{1: true, 2: true, 3: true} // 4 was closed, or is gone
	answered := map[int64]bool{2: true}
	got := GapWakeupsPending(candidates, open, answered)
	if len(got) != 3 {
		t.Fatalf("GapWakeupsPending = %+v, want the three open messages", got)
	}
	if got[0].Answered || !got[1].Answered || got[2].Answered {
		t.Errorf("answered flags = %v, %v, %v; want false, true, false", got[0].Answered, got[1].Answered, got[2].Answered)
	}
	if len(GapWakeupsPending(candidates, nil, nil)) != 0 {
		t.Errorf("no open message must plan nothing")
	}
}

func TestGapFillStateOfShowsTheLedgerState(t *testing.T) {
	now := "2026-03-20T00:00:00Z"
	recent := GapCandidate{Gap: RecordedGap{Connector: "imap", To: "2026-03-15T00:00:00Z"}}
	old := GapCandidate{Gap: RecordedGap{Connector: "imap", To: "2026-02-01T00:00:00Z"}}
	givenUp := GapCandidate{Gap: RecordedGap{Connector: "imap", To: "2026-03-15T00:00:00Z", FillGivenUpAt: "2026-03-18T00:00:00Z"}, Attempts: 3}
	noReader := GapCandidate{Gap: RecordedGap{Connector: "sms_gateway", To: "2026-03-15T00:00:00Z"}}
	unknown := GapCandidate{Gap: RecordedGap{Connector: "nowhere", To: "2026-03-15T00:00:00Z"}}
	cases := []struct {
		name string
		c    GapCandidate
		want string
	}{
		{"recent", recent, GapStatePending},
		{"ended long ago", old, GapStateTooOld},
		{"given up", givenUp, GapStateGivenUp},
		{"connector that cannot read back", noReader, GapStateNoReader},
		{"connector not in the catalog", unknown, GapStateNoReader},
	}
	for _, c := range cases {
		if got := GapFillStateOf(c.c, now); got != c.want {
			t.Errorf("%s: GapFillStateOf = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestGapFillOfGapByHandGoesPastAgeAndGiveUpOnly(t *testing.T) {
	in := GapFillInput{Now: "2026-03-20T00:00:00Z",
		Read:   map[string]GapReaders{"imap": {Folders: true}},
		Passed: map[GapSource]bool{{Connector: "imap", Account: "pro"}: true}}
	old := GapCandidate{Gap: RecordedGap{Connector: "imap", Account: "pro", Channel: "INBOX",
		From: "2026-01-30T00:00:00Z", To: "2026-02-01T00:00:00Z"}, Attempts: 3}
	if _, reason := GapFillOfGap(old, in, false); reason != GapSkipGivenUp {
		t.Errorf("automatic: reason = %q, want %q", reason, GapSkipGivenUp)
	}
	fill, reason := GapFillOfGap(old, in, true)
	if reason != "" || fill.To != "2026-02-01T00:00:00Z" {
		t.Errorf("by hand: fill = %+v, reason = %q; want the old window filled", fill, reason)
	}
	noReader := GapCandidate{Gap: RecordedGap{Connector: "imap", Account: "pro", Channel: "INBOX",
		To: "2026-03-15T00:00:00Z"}}
	if _, reason := GapFillOfGap(noReader, GapFillInput{Now: in.Now}, true); reason != GapSkipNoReader {
		t.Errorf("by hand, no reader: reason = %q, want %q", reason, GapSkipNoReader)
	}
}
