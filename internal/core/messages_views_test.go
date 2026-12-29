package core

import (
	"reflect"
	"strings"
	"testing"
)

func TestFirstWordsEdgeCases(t *testing.T) {
	if got := FirstWords("one two three", 0); got != "one two three" {
		t.Errorf("default limit short text: got %q", got)
	}
	words45 := strings.Repeat("word ", 45)
	if got := len(strings.Fields(FirstWords(words45, 0))); got != ViewWords+1 {
		t.Errorf("default limit truncation word count = %d, want %d", got, ViewWords+1)
	}
	if got := FirstWords("a b c …", 3); got != "a b c …" {
		t.Errorf("trailing ellipsis preserved: got %q", got)
	}
	if got := FirstWords("a b c d", 3); got != "a b c …" {
		t.Errorf("truncated with ellipsis: got %q", got)
	}
}

func TestIsSourceFailingCases(t *testing.T) {
	if IsSourceFailing([]string{"e1", "e2"}, "WARN:") {
		t.Error("fewer than ViewFailingPasses should not fail")
	}
	if IsSourceFailing([]string{"e1", "", "e3"}, "WARN:") {
		t.Error("empty error string should not fail")
	}
	if IsSourceFailing([]string{"e1", "WARN: minor", "e3"}, "WARN:") {
		t.Error("warning-prefixed entry should not fail")
	}
	if !IsSourceFailing([]string{"e1", "e2", "e3"}, "WARN:") {
		t.Error("three hard errors should fail")
	}
}

func TestCaseReasonCases(t *testing.T) {
	cases := []struct {
		state, deadline, now, want string
	}{
		{"ouvert", "2026-01-01T10:00:00", "2026-01-02T09:00:00", CaseReasonLate},
		{"ouvert", "2026-01-02T10:00:00", "2026-01-02T09:00:00", CaseReasonToday},
		{"attente_titulaire", "2026-01-05T10:00:00", "2026-01-02T09:00:00", CaseReasonWaiting},
		{"ouvert", "short", "2026-01-02", ""},
		{"ouvert", "", "2026-01-02", ""},
		{"ouvert", "2026-01-05", "2026-01-02", ""},
	}
	for _, tc := range cases {
		if got := CaseReason(tc.state, tc.deadline, tc.now); got != tc.want {
			t.Errorf("CaseReason(%q, %q, %q) = %q, want %q", tc.state, tc.deadline, tc.now, got, tc.want)
		}
	}
}

func TestWordsAroundCases(t *testing.T) {
	text := "w0 w1 w2 w3 w4 w5 w6 target w8 w9 w10 w11"
	if got := WordsAround(text, func(s string) bool { return strings.Contains(s, "w1") }, 4); !strings.HasPrefix(got, "w0 w1") {
		t.Errorf("first window: got %q", got)
	}
	shifted := WordsAround(text, func(s string) bool { return strings.Contains(s, "target") }, 4)
	if !strings.HasPrefix(shifted, "… ") {
		t.Errorf("middle window should start with ellipsis: got %q", shifted)
	}
	if got := WordsAround(text, nil, 3); got != "w0 w1 w2 …" {
		t.Errorf("nil predicate fallback: got %q", got)
	}
	if got := WordsAround(text, func(string) bool { return false }, 3); got != "w0 w1 w2 …" {
		t.Errorf("no-match fallback: got %q", got)
	}
}

func TestCloseNamesAccentTieAndCap(t *testing.T) {
	got := CloseNames("Café", []string{"Cafe", "cafe-extra", "caf", "cafz", "cafx", "unrelated"})
	if len(got) > ViewShortList {
		t.Fatalf("CloseNames len = %d, want <= %d (%v)", len(got), ViewShortList, got)
	}
	if len(got) == 0 || got[0] != "cafe" {
		t.Errorf("expected exact folded match 'cafe' first, got %v", got)
	}
	if len(CloseNames("abcd", []string{"xyz"})) != 0 {
		t.Error("expected no match for unrelated name")
	}
}

func TestChooseConversationsAndAtCore(t *testing.T) {
	shown, left := ChooseConversations([]int64{1, 1}, []int64{1, 2, 3, 4, 5, 6}, []int64{5, 99, 2})
	if left != 1 {
		t.Errorf("left = %d, want 1", left)
	}
	want := []int64{1, 2, 3, 5, 4}
	if !reflect.DeepEqual(shown, want) {
		t.Errorf("shown = %v, want %v", shown, want)
	}

	if got := AtCore([]int64{1, 2}, []int64{9}, nil); !reflect.DeepEqual(got, []int64{1, 2}) {
		t.Errorf("few conversations passthrough: got %v", got)
	}
	if got := AtCore([]int64{1, 2, 3}, []int64{2, 2, 3}, []int64{1}); !reflect.DeepEqual(got, []int64{1, 2}) {
		t.Errorf("AtCore direct + majority: got %v, want [1 2]", got)
	}
}

func TestOrderAttendeesAndLatestMeetingMessages(t *testing.T) {
	org := int64(3)
	got := OrderAttendees([]int64{1, 2, 3, 2, 4}, &org, map[int64]bool{4: true, 2: false})
	want := []int64{3, 4, 1, 2}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("OrderAttendees = %v, want %v", got, want)
	}

	msgs := []MeetingMessage{
		{ID: 1, ReceivedAt: "2026-01-01T00:00:00Z", FromOwner: false, Direct: false},
		{ID: 2, ReceivedAt: "2026-01-02T00:00:00Z", FromOwner: false, Direct: true},
		{ID: 3, ReceivedAt: "2026-01-03T00:00:00Z", FromOwner: false, Direct: true},
		{ID: 4, ReceivedAt: "2026-01-04T00:00:00Z", FromOwner: false, Direct: true},
		{ID: 5, ReceivedAt: "2026-01-05T00:00:00Z", FromOwner: false, Direct: true},
		{ID: 6, ReceivedAt: "2026-01-06T00:00:00Z", FromOwner: false, Direct: true},
		{ID: 7, ReceivedAt: "2026-01-07T00:00:00Z", FromOwner: true, Direct: false},
		{ID: 8, ReceivedAt: "2026-01-08T00:00:00Z", FromOwner: true, Direct: true},
	}
	if got := LatestMeetingMessages(msgs, false, "", map[int64]bool{8: true}); len(got) != 1 || got[0].ID != 7 {
		t.Errorf("non-close latest with seen filter: got %+v, want [ID:7]", got)
	}
	if got := LatestMeetingMessages(msgs, false, "2026-01-09T00:00:00Z", nil); len(got) != 0 {
		t.Errorf("non-close after sinceISO: got %+v, want empty", got)
	}
	closeMsgs := LatestMeetingMessages(msgs, true, "", nil)
	if len(closeMsgs) != 7 {
		t.Fatalf("close msgs count = %d (%+v), want 7", len(closeMsgs), closeMsgs)
	}
	if closeMsgs[0].ID != 2 || closeMsgs[len(closeMsgs)-1].ID != 8 {
		t.Errorf("close msgs prioritized direct edges: got %+v", closeMsgs)
	}
}
