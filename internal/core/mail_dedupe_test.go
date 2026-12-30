package core

import (
	"reflect"
	"testing"
)

func dedupeLine(id int64, receivedAt, status, iid, ref string, channel int64, conversation string) DuplicateLine {
	return DuplicateLine{ID: id, ReceivedAt: receivedAt, Status: status, InternetMessageID: iid,
		MessageRef: ref, ChannelID: channel, ConversationRef: conversation}
}

func TestShortGraphID(t *testing.T) {
	if got := ShortGraphID(""); got != "" {
		t.Errorf("ShortGraphID('') = %q", got)
	}
	if got := ShortGraphID("AAMkADk3ZGUwY2Q"); got != "AAMkADk3ZGUwY2Q" {
		t.Errorf("a short id must stay as is, got %q", got)
	}
	if got := ShortGraphID("AAMkADk3ZGUwY2QxAA"); got != "AAMkADk3ZGUwY2QxAA" {
		t.Errorf("18 characters must stay as is, got %q", got)
	}
	long := "AAMkADk3ZGUwY2QxAAYAAA="
	if got := ShortGraphID(long); got != "AAMkADk3ZGUwY2QxAA…" {
		t.Errorf("a longer id must be cut at 18 with an ellipsis, got %q", got)
	}
}

func TestDuplicatePairsGroupsAndSkips(t *testing.T) {
	lines := []DuplicateLine{
		dedupeLine(1, "2026-01-02T10:00:00Z", "nouveau", "", "r1", 7, ""),
		dedupeLine(2, "2026-01-02T10:00:00Z", "ignore", "iid-a", "r2", 7, ""),
		dedupeLine(3, "2026-01-02T10:00:00Z", "nouveau", "iid-b", "", 7, ""),
		dedupeLine(4, "2026-01-02T10:00:00Z", "nouveau", "iid-c", "r4", 7, ""),
	}
	if pairs := DuplicatePairs(lines); len(pairs) != 0 {
		t.Errorf("unqualified rows must give no pair, got %v", pairs)
	}
}

func TestDuplicatePairsScopedPerAccount(t *testing.T) {
	line := func(id int64, system, account string) DuplicateLine {
		l := dedupeLine(id, "2026-01-02T10:00:00Z", "nouveau", "iid-a", "r", 7, "")
		l.System, l.AccountID = system, account
		return l
	}
	tests := []struct {
		name  string
		lines []DuplicateLine
		keeps []int64
	}{
		{"two accounts", []DuplicateLine{line(1, "mail", "1"), line(2, "mail", "2")}, []int64{}},
		{"two systems", []DuplicateLine{line(1, "mail", "1"), line(2, "gmail", "1")}, []int64{}},
		{"one account", []DuplicateLine{line(1, "mail", "1"), line(2, "mail", "1")}, []int64{1}},
		{"no account on either", []DuplicateLine{line(1, "", ""), line(2, "", "")}, []int64{1}},
		{"one pair per account", []DuplicateLine{
			line(1, "mail", "1"), line(2, "mail", "2"), line(3, "mail", "1"), line(4, "mail", "2"),
		}, []int64{1, 2}},
	}
	for _, tt := range tests {
		keeps := []int64{}
		for _, pair := range DuplicatePairs(tt.lines) {
			keeps = append(keeps, pair.KeepID)
		}
		if !reflect.DeepEqual(keeps, tt.keeps) {
			t.Errorf("%s: kept %v, want %v", tt.name, keeps, tt.keeps)
		}
	}
}

func TestDuplicatePairsKeepsOldest(t *testing.T) {
	lines := []DuplicateLine{
		dedupeLine(9, "2026-01-02T10:01:00Z", "nouveau", "iid-a", "r9", 7, ""),
		dedupeLine(5, "2026-01-02T10:00:00Z", "nouveau", "iid-a", "r5", 7, ""),
		dedupeLine(12, "2026-01-02T10:00:30Z", "nouveau", "iid-a", "r12", 7, ""),
	}
	pairs := DuplicatePairs(lines)
	want := []DuplicatePair{{InternetMessageID: "iid-a", KeepID: 5, DuplicateIDs: []int64{12, 9},
		NewRef: "r9", Movable: false}}
	if !reflect.DeepEqual(pairs, want) {
		t.Errorf("DuplicatePairs must keep the oldest row and take the newest remote id, got %+v", pairs)
	}
}

func TestDuplicatePairsTieBreaksOnID(t *testing.T) {
	lines := []DuplicateLine{
		dedupeLine(21, "2026-01-02T10:00:00Z", "nouveau", "iid-a", "r21", 7, ""),
		dedupeLine(20, "2026-01-02T10:00:00Z", "nouveau", "iid-a", "r20", 7, ""),
	}
	pairs := DuplicatePairs(lines)
	if pairs[0].KeepID != 20 || !reflect.DeepEqual(pairs[0].DuplicateIDs, []int64{21}) ||
		pairs[0].NewRef != "r21" {
		t.Errorf("an equal instant must fall back to the id, got %+v", pairs[0])
	}
}

func TestDuplicatePairsGroupsOldestFirst(t *testing.T) {
	lines := []DuplicateLine{
		dedupeLine(1, "2026-01-03T10:00:00Z", "nouveau", "iid-late", "x1", 7, ""),
		dedupeLine(2, "2026-01-03T10:00:00Z", "nouveau", "iid-late", "x2", 7, ""),
		dedupeLine(3, "2026-01-02T10:00:00Z", "nouveau", "iid-early", "x3", 7, ""),
		dedupeLine(4, "2026-01-02T10:00:00Z", "nouveau", "iid-early", "x4", 7, ""),
	}
	pairs := DuplicatePairs(lines)
	if len(pairs) != 2 || pairs[0].InternetMessageID != "iid-early" ||
		pairs[1].InternetMessageID != "iid-late" {
		t.Errorf("pairs must answer oldest group first, got %+v", pairs)
	}
}

func TestDuplicatePairsMovables(t *testing.T) {
	base := "2026-01-02T10:00:00Z"
	tests := []struct {
		name     string
		lines    []DuplicateLine
		movables []bool
	}{
		{"same channel and instant", []DuplicateLine{
			dedupeLine(1, base, "nouveau", "iid", "r1", 7, ""),
			dedupeLine(2, base, "nouveau", "iid", "r2", 7, ""),
		}, []bool{true}},
		{"same conversation, another channel", []DuplicateLine{
			dedupeLine(1, base, "nouveau", "iid", "r1", 7, "conv-9"),
			dedupeLine(2, base, "nouveau", "iid", "r2", 8, "conv-9"),
		}, []bool{true}},
		{"an empty conversation ref does not link", []DuplicateLine{
			dedupeLine(1, base, "nouveau", "iid", "r1", 7, ""),
			dedupeLine(2, base, "nouveau", "iid", "r2", 8, ""),
		}, []bool{false}},
		{"another conversation ref does not link", []DuplicateLine{
			dedupeLine(1, base, "nouveau", "iid", "r1", 7, "conv-1"),
			dedupeLine(2, base, "nouveau", "iid", "r2", 8, "conv-2"),
		}, []bool{false}},
		{"another instant is not movable", []DuplicateLine{
			dedupeLine(1, base, "nouveau", "iid", "r1", 7, ""),
			dedupeLine(2, "2026-01-02T10:00:01Z", "nouveau", "iid", "r2", 7, ""),
		}, []bool{false}},
		{"self-sent mail is not movable", []DuplicateLine{
			dedupeLine(1, base, "nouveau", "iid", "r1", 7, ""),
			dedupeLine(2, base, "nouveau", "iid", "r2", 8, ""),
		}, []bool{false}},
		{"one off duplicate unmoves the pair", []DuplicateLine{
			dedupeLine(1, base, "nouveau", "iid", "r1", 7, ""),
			dedupeLine(2, base, "nouveau", "iid", "r2", 7, ""),
			dedupeLine(3, base, "nouveau", "iid", "r3", 8, ""),
		}, []bool{false}},
	}
	for _, tt := range tests {
		pairs := DuplicatePairs(tt.lines)
		movables := make([]bool, len(pairs))
		for i, pair := range pairs {
			movables[i] = pair.Movable
		}
		if !reflect.DeepEqual(movables, tt.movables) {
			t.Errorf("%s: movables %+v, want %+v", tt.name, movables, tt.movables)
		}
	}
}
