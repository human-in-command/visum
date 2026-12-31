package main

import (
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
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

func TestRulesFirst(t *testing.T) {
	object := core.NewOrderedObject()
	for _, key := range []string{"titulaire", "shorter_forms", "role", "regles", "regles_a_trier", "health", "autres_regles"} { //nolint:misspell // internal keys
		object.Set(key, core.StringValue(key))
	}
	got := rulesFirst(core.ObjectValue(object)).Object.Keys()
	want := []string{"titulaire", "autres_regles", "regles", "regles_a_trier", "shorter_forms", "role", "health"} //nolint:misspell // internal keys
	if !slices.Equal(got, want) {
		t.Errorf("order: got %v, want %v", got, want)
	}
}
