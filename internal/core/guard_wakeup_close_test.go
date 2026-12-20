// Pure unit tests of the wake-up close selection rules (ported from `tests/test_wakeup_close.py`).

package core

import (
	"slices"
	"testing"
)

func wakeupMsgIDs(items []WakeupMessageStatus) []int64 {
	out := make([]int64, len(items))
	for i, item := range items {
		out[i] = item.ID
	}
	return out
}

func TestSelectOpenWakeupMessagesOnlyOpenInWakeup(t *testing.T) {
	msgs := []WakeupMessageStatus{
		{ID: 1, Status: "nouveau"}, //nolint:misspell // stored status value
		{ID: 2, Status: "a_lire"},
		{ID: 3, Status: "a_repondre"},
		{ID: 4, Status: "propose"},
		{ID: 5, Status: "envoye"},
		{ID: 6, Status: "clos"},
		{ID: 7, Status: "ignore"},
		{ID: 8, Status: ""},
		{ID: 9, Status: "nouveau"},     //nolint:misspell // open, but outside this wake-up
		{ID: 10, Status: "a_repondre"}, // open, but outside this wake-up
	}
	got := SelectOpenWakeupMessages(msgs, []int64{1, 2, 3, 4, 5, 6, 7, 8}, true, "")
	if want := []int64{1, 2, 3, 4}; !slices.Equal(wakeupMsgIDs(got), want) {
		t.Fatalf("got %v, want %v", wakeupMsgIDs(got), want)
	}
}

func TestSelectOpenWakeupMessagesSkipsTargetStatus(t *testing.T) {
	msgs := []WakeupMessageStatus{
		{ID: 11, Status: "nouveau"}, //nolint:misspell // stored status value
		{ID: 12, Status: "a_lire"},
		{ID: 13, Status: "a_repondre"},
		{ID: 14, Status: "clos"},
	}
	got := SelectOpenWakeupMessages(msgs, []int64{11, 12, 13, 14}, true, "a_lire")
	if want := []int64{11, 13}; !slices.Equal(wakeupMsgIDs(got), want) {
		t.Fatalf("got %v, want %v", wakeupMsgIDs(got), want)
	}
}

func TestSelectOpenWakeupMessagesDeduplicatesAndHandlesEmpty(t *testing.T) {
	msgs := []WakeupMessageStatus{
		{ID: 0, Status: "nouveau"},  //nolint:misspell // stored status value
		{ID: 21, Status: "nouveau"}, //nolint:misspell // stored status value
		{ID: 21, Status: "nouveau"}, //nolint:misspell // stored status value
		{ID: 22, Status: "a_lire"},
	}
	got := SelectOpenWakeupMessages(msgs, nil, false, "")
	if want := []int64{21, 22}; !slices.Equal(wakeupMsgIDs(got), want) {
		t.Fatalf("got %v, want %v", wakeupMsgIDs(got), want)
	}
	if empty := SelectOpenWakeupMessages(nil, []int64{21}, true, ""); len(empty) != 0 {
		t.Fatalf("expected empty, got %v", empty)
	}
	if empty := SelectOpenWakeupMessages(msgs, []int64{}, true, ""); len(empty) != 0 {
		t.Fatalf("expected empty for empty wakeupIDs, got %v", empty)
	}
}

func TestRemainingOpenWakeupCount(t *testing.T) {
	if got := RemainingOpenWakeupCount(3, ""); got != 3 {
		t.Fatalf("empty target: got %d, want 3", got)
	}
	for _, openStatus := range OpenMessageStatuses {
		if got := RemainingOpenWakeupCount(3, openStatus); got != 3 {
			t.Fatalf("open status %q: got %d, want 3", openStatus, got)
		}
	}
	for _, terminal := range TerminalMessageStatuses {
		if got := RemainingOpenWakeupCount(3, terminal); got != 0 {
			t.Fatalf("terminal status %q: got %d, want 0", terminal, got)
		}
	}
}
