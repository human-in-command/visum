package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/store"
)

func TestCountOtherRules(t *testing.T) {
	targets := map[string][]string{"person": {"Elena"}}
	listed := []store.RuleLine{{ID: 1}, {ID: 2, Targets: targets}, {ID: 3, Targets: targets}}
	if got := countOtherRules(listed, []store.RuleLine{{ID: 3, Targets: targets}}); got != 1 {
		t.Errorf("got %d, want the one targeted rule welcome does not show", got)
	}
}
