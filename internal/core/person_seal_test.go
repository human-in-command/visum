package core

import (
	"reflect"
	"testing"
)

func TestSealRefusals(t *testing.T) {
	if SealOptionsValid(false, true) {
		t.Error("--apply without --purge must be refused")
	}
	for _, options := range [][2]bool{{false, false}, {true, false}, {true, true}} {
		if !SealOptionsValid(options[0], options[1]) {
			t.Errorf("purge=%v apply=%v must be accepted", options[0], options[1])
		}
	}
	if SealAllowed(true) || !SealAllowed(false) {
		t.Error("only the owner may not be sealed")
	}
}

func TestSealDecisionIsIdempotent(t *testing.T) {
	const first, later = "2026-01-02T03:04:05Z", "2026-02-03T04:05:06Z"
	if value, changed := SealDecision("", first); value != first || !changed {
		t.Errorf("first seal: %q %v", value, changed)
	}
	if value, changed := SealDecision(first, later); value != first || changed {
		t.Errorf("second seal: %q %v", value, changed)
	}
}

// The purge answer is built from numbers only, so no text of a message can be emitted through it.
func TestSealPurgeCountsCarryNoText(t *testing.T) {
	kind := reflect.TypeOf(SealPurgeCounts{})
	for i := range kind.NumField() {
		if field := kind.Field(i); field.Type.Kind() != reflect.Int64 {
			t.Errorf("%s is a %s, not a count", field.Name, field.Type)
		}
	}
}
