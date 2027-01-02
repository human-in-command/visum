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

func TestAReachDropsTheSealedConversationsLast(t *testing.T) {
	statements := reachPeopleStatements()
	if statements[len(statements)-1] != reachSealedChannelDrop || !slices.Contains(statements, reachCaseFill) {
		t.Fatalf("the sealed conversations leave after the cases are filled: %v", statements)
	}
	if !strings.Contains(messageInReach("t.message_id"), authorUnsealed("m")) {
		t.Error(messageInReach("t.message_id"))
	}
}

func TestReachMergedFillUsesExistsOnTempViews(t *testing.T) {
	got := reachMergedFill()
	if strings.Contains(got, "IN (SELECT id FROM temp.") {
		t.Errorf("reachMergedFill must use EXISTS instead of IN subquery: %s", got)
	}
	for _, s := range reachMergedSources {
		want := "WHERE EXISTS (SELECT 1 FROM temp." + s[1] + " t WHERE t.id=m.ligne)"
		if !strings.Contains(got, want) {
			t.Errorf("reachMergedFill missing %q: %s", want, got)
		}
	}
}
