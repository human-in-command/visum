package main

import (
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/store"
)

func TestCountOtherRules(t *testing.T) {
	writing, closing := []string{"writing"}, []string{"closing", "writing"}
	listed := []store.RuleLine{
		{ID: 1, Moments: writing}, {ID: 2, Moments: closing}, {ID: 3, Moments: []string{"resuming"}}, {ID: 4, ToSort: true},
	}
	n, moments := countOtherRules(listed, []store.RuleLine{listed[2]})
	if n != 3 || !slices.Equal(moments, []string{"writing", "closing", "to_sort"}) {
		t.Errorf("got %d %v, want the three rules welcome does not show and their moments", n, moments)
	}
	if n, moments := countOtherRules(listed[2:3], listed[2:3]); n != 0 || len(moments) != 0 {
		t.Errorf("got %d %v, want nothing when welcome shows every rule", n, moments)
	}
}
