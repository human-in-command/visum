package store

import (
	"encoding/json"
	"testing"
)

func TestBriefMessageBefore(t *testing.T) {
	cases := []struct {
		name    string
		ownerAt string
		ownerID int64
		lastAt  string
		lastID  int64
		want    bool
	}{
		{"owner strictly earlier", "2026-12-26T13:00:00Z", 1, "2027-01-01T08:00:00Z", 42, true},
		{"owner strictly later", "2027-01-01T09:00:00Z", 43, "2027-01-01T08:00:00Z", 42, false},
		{"same instant owner lower id", "2027-01-01T08:00:00Z", 10, "2027-01-01T08:00:00Z", 11, true},
		{"same instant owner higher id", "2027-01-01T08:00:00Z", 12, "2027-01-01T08:00:00Z", 11, false},
		{"same message", "2027-01-01T08:00:00Z", 11, "2027-01-01T08:00:00Z", 11, false},
		{"equivalent UTC forms tie-break on id", "2027-01-01T08:00:00+00:00", 5, "2027-01-01T08:00:00Z", 9, true},
		{"fractional seconds after whole second", "2027-01-01T08:00:00.500Z", 5, "2027-01-01T08:00:00Z", 9, false},
		{"empty timestamps tie-break on id", "", 5, "", 9, true},
	}
	for _, tc := range cases {
		if got := briefMessageBefore(tc.ownerAt, tc.ownerID, tc.lastAt, tc.lastID); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestBriefPointLineJSONOmitsOwnerLastWordBefore(t *testing.T) {
	a := BriefPointLine{
		State:               "to_handle",
		LastMessage:         BriefMessageLine{ID: 42, Author: "Daniel", AtLocal: "2027-01-01T09:00:00+01:00", Excerpt: "Hi"},
		OwnerLastWord:       &BriefMessageLine{ID: 1, Author: "Owner", AtLocal: "2026-12-26T14:00:00+01:00", Excerpt: "Old"},
		OwnerLastWordBefore: true,
	}
	b := a
	b.OwnerLastWordBefore = false
	rawA, errA := json.Marshal(a)
	rawB, errB := json.Marshal(b)
	if errA != nil || errB != nil || string(rawA) != string(rawB) {
		t.Fatalf("JSON differs: %v / %v\na=%s\nb=%s", errA, errB, rawA, rawB)
	}
}
