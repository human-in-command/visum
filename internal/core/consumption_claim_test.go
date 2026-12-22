// Which messages the use of a pre-flight answers, and who it is for a claim. No test opens a database.

package core

import (
	"reflect"
	"testing"
)

func TestConsumedMessageIDsNamesEachMessageOnce(t *testing.T) {
	id := func(n int64) *int64 { return &n }
	if got := ConsumedMessageIDs(nil, id(42), id(42), id(7)); !reflect.DeepEqual(got, []int64{42, 7}) {
		t.Errorf("got %v, want [42 7]", got)
	}
	if got := ConsumedMessageIDs(nil, nil); len(got) != 0 {
		t.Errorf("no message named: got %v", got)
	}
}

func TestClaimKeyID(t *testing.T) {
	cases := []struct {
		name          string
		authenticated int64
		presented     bool
		found, want   int64
	}{
		{"authenticated key", 3, false, 0, 3},
		{"no key", 0, false, 0, 0},
		{"open mode, presented and known", 0, true, 5, 5},
		// an unknown or revoked key is nobody's: it does not hold the claim taken without a key
		{"open mode, presented and unknown", 0, true, 0, -1},
	}
	for _, c := range cases {
		if got := ClaimKeyID(c.authenticated, c.presented, c.found); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}
