// Pure tests of the `reading seen` helpers of #453: the kept groups, the sorted ids, and the
// numeric order of the conversations the refusal cites. No database, no server.

package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/store"
)

func TestReadingGroupsChosenKeepsTheNamedConversations(t *testing.T) {
	seven, eight := int64(7), int64(8)
	groups := []store.ReadingOldGroup{
		{Conversation: &seven, IDs: []int64{3}},
		{Conversation: &eight, IDs: []int64{5, 4}},
		{Conversation: nil, IDs: []int64{6}},
	}
	kept := readingGroupsChosen(groups, map[int64]bool{8: true})
	if len(kept) != 1 || kept[0].Conversation == nil || *kept[0].Conversation != 8 {
		t.Fatalf("kept: %+v", kept)
	}
	if got := readingChosenIDs(kept); len(got) != 2 || got[0] != 4 || got[1] != 5 {
		t.Fatalf("ids sorted: %v", got)
	}
}

func TestReadingGroupsChosenWithoutANameKeepsEveryGroup(t *testing.T) {
	seven := int64(7)
	groups := []store.ReadingOldGroup{{Conversation: &seven, IDs: []int64{3}}, {Conversation: nil, IDs: []int64{6}}}
	if kept := readingGroupsChosen(groups, map[int64]bool{}); len(kept) != 2 {
		t.Fatalf("kept: %+v", kept)
	}
}

func TestReadingConversationsTextSortsNumbersNotText(t *testing.T) {
	if got := readingConversationsText(map[int64]bool{10: true, 7: true}); got != "7, 10" {
		t.Fatalf("numeric order: %q", got)
	}
	if got := readingConversationsText(map[int64]bool{42: true}); got != "42" {
		t.Fatalf("one conversation: %q", got)
	}
}
