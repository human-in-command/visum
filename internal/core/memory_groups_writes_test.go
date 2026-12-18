// Unit tests of the pure group rules: which memberships really change, and when a change needs
// the owner's approval. No database, no I/O.

package core

import (
	"reflect"
	"testing"
)

func TestGroupChangesKeepsEachRealChangeOnce(t *testing.T) {
	members := map[int64]bool{2: true, 4: true}
	// Adding: the one already in is not a change, the repeats count once.
	adding := GroupChanges(members, []int64{3, 3, 2}, false)
	if !reflect.DeepEqual(adding, []int64{3}) {
		t.Errorf("the additions: %v", adding)
	}
	// Taking out: the one not in is not a change.
	taking := GroupChanges(members, []int64{2, 9}, true)
	if !reflect.DeepEqual(taking, []int64{2}) {
		t.Errorf("the removals: %v", taking)
	}
	if changes := GroupChanges(members, nil, false); len(changes) != 0 {
		t.Errorf("nothing to change: %v", changes)
	}
}

func TestGroupNeedsApprovalOnlyForARealChangeInAUsedGroup(t *testing.T) {
	if GroupNeedsApproval(0, 3) {
		t.Error("no change, no approval")
	}
	if GroupNeedsApproval(2, 0) {
		t.Error("an unused group needs no approval")
	}
	if !GroupNeedsApproval(1, 1) {
		t.Error("a real change in a used group needs the owner's approval")
	}
}
