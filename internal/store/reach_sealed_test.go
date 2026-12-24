// What a sealed person gives away: nothing to a key with a reach, and no date of their messages to anyone. Pure.

package store

import (
	"slices"
	"strings"
	"testing"
)

func TestAReachDropsTheSealedPeopleAfterItHasFilledThem(t *testing.T) {
	statements := reachPeopleStatements()
	drop, merged := slices.Index(statements, reachSealedDrop), slices.Index(statements, reachMergedFill())
	if drop < 0 || drop < merged {
		t.Fatalf("the sealed people are dropped after every fill: %v", statements)
	}
	if !strings.Contains(reachSealedDrop, sealedPersonIDsSQL) {
		t.Error(reachSealedDrop)
	}
}

func TestNoSearchResultDatesTheMessagesOfASealedPerson(t *testing.T) {
	if !strings.Contains(searchMetaPersonSQL, "p.scelle_le IS NULL") {
		t.Error(searchMetaPersonSQL)
	}
}
