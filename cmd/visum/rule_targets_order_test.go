package main

import (
	"reflect"
	"testing"

	"github.com/human-in-command/visum/internal/store"
)

func TestOrderedRuleAxesKeepsTheStoredOrder(t *testing.T) {
	rule := store.RuleLine{
		Targets:     map[string][]string{"person": {"Ann (#1)"}, "conversation_type": {"chat_1a1"}, "topic": {"T (#2)"}},
		TargetOrder: []string{"person", "conversation_type"},
	}
	got := orderedRuleAxes(rule)
	want := []string{"person", "conversation_type", "topic"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
