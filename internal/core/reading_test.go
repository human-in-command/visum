// Pure unit tests of the reading summary (ported from tests/test_services_lecture.py): grouping,
// shown counts, the fresh cap, old unread, and the weekly review helpers.
package core

import (
	"testing"
	"time"
)

func readingPair(id, conversation int64, received, author string, authorID int64) ReadingPair {
	conv := conversation
	pid := authorID
	var pidPtr *int64
	if authorID != 0 {
		pidPtr = &pid
	}
	return ReadingPair{
		Message: ReadingMessage{
			ID: id, ConversationID: &conv, ReceivedAt: received,
			AuthorName: author, AuthorPersonID: pidPtr,
		},
		State: StateToRead,
	}
}

func TestGroupReadingAndSummary(t *testing.T) {
	pairs := []ReadingPair{
		readingPair(1, 10, "2026-10-20T08:00:00Z", "Nadia Essai", 0),
		readingPair(2, 10, "2026-10-20T09:00:00Z", "Nadia Essai", 0),
		readingPair(3, 20, "2026-10-20T07:00:00Z", "Claire Essai", 5),
	}
	groups := GroupReading(pairs, nil, map[int64]bool{5: true})
	if len(groups) != 2 {
		t.Fatalf("two groups expected, got %d", len(groups))
	}
	// Known sender first, even though the other group is more recent.
	if groups[0].ConversationID == nil || *groups[0].ConversationID != 20 {
		t.Fatalf("known group first: %+v", groups[0])
	}
	if groups[1].Messages != 2 || len(groups[1].IDs) != 2 || groups[1].IDs[0] != 1 {
		t.Fatalf("group shape: %+v", groups[1])
	}
	rows := []ReadingHistoryRow{
		{ID: ptr(int64(1)), After: "[1, 2]"},
		{ID: ptr(int64(2)), After: "[1, 2]"},
	}
	shown := ReadingShownCounts(rows, groups)
	if shown[10] != 2 || shown[20] != 0 {
		t.Fatalf("shown counts: %v", shown)
	}
	// A message never shown makes its group fresh again: the count is the minimum per message.
	partialRows := []ReadingHistoryRow{
		{ID: ptr(int64(1)), After: "[1]"},
		{ID: ptr(int64(2)), After: "[1]"},
	}
	if got := ReadingShownCounts(partialRows, groups); got[10] != 0 {
		t.Fatalf("unshown message resets the group count: %v", got)
	}
	summary := SummarizeReading(groups, shown, ReadingGroupsMax)
	if len(summary.Groups) != 1 || len(summary.Old) != 1 {
		t.Fatalf("summary split: %+v", summary)
	}
	if summary.OldCount.Groups != 1 || summary.OldCount.Messages != 2 {
		t.Fatalf("old count: %+v", summary.OldCount)
	}
	if ids := ReadingShownIDs(summary); len(ids) != 1 || ids[0] != 3 {
		t.Fatalf("shown ids: %v", ids)
	}
}

func TestReadingShownValueSortsAndDeduplicates(t *testing.T) {
	if got := ReadingShownValue([]int64{3, 1, 3, 2}); got != "[1, 2, 3]" {
		t.Fatalf("got %q", got)
	}
}

func TestSummarizeReadingCapsFreshGroups(t *testing.T) {
	groups := []ReadingGroup{}
	for i := 0; i < 7; i++ {
		id := int64(i + 1)
		groups = append(groups, ReadingGroup{ConversationID: &id, IDs: []int64{id}, Messages: 2})
	}
	summary := SummarizeReading(groups, nil, 5)
	if len(summary.Groups) != 5 || summary.Remaining.Groups != 2 || summary.Remaining.Messages != 4 {
		t.Fatalf("cap: %+v", summary)
	}
}

func TestSuggestMuteNeedsTwoReviews(t *testing.T) {
	conv := int64(10)
	old := []ReadingGroup{{ConversationID: &conv}}
	if got := SuggestMute(old, map[int64]int{10: 1}); len(got) != 0 {
		t.Fatalf("one review is not enough: %v", got)
	}
	if got := SuggestMute(old, map[int64]int{10: 2}); len(got) != 1 || got[0] != 10 {
		t.Fatalf("two reviews suggest mute: %v", got)
	}
}

func TestWeeklyReviewHelpers(t *testing.T) {
	table, err := ReadScheduleTable(NewINI())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 23, 7, 0, 0, 0, time.UTC) // a Friday
	loc := time.UTC
	if !table.IsWeeklyReview("8h", now, loc) {
		t.Fatal("Friday 08:00 is the default weekly review")
	}
	if table.IsWeeklyReview("13h", now, loc) {
		t.Fatal("13:00 is not the weekly review")
	}
	if got := table.NextWeeklyReviewDate(now, loc); got != "2026-10-23" {
		t.Fatalf("next review today included: %q", got)
	}
}
