//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestMarkReadsTheMailThroughTheCut(t *testing.T) {
	for name, query := range map[string]string{"mail": markMailSQL, "problems": markProblemsSQL} {
		if strings.Contains(query, "main.") || !regexp.MustCompile(`(FROM|JOIN) message m\b`).MatchString(query) {
			t.Errorf("%s does not read the message through the cut: %s", name, query)
		}
	}
	if !slices.Contains(ReachShadowedTables(), "message") {
		t.Error("message is not cut")
	}
}

func TestApprovalUseIsReadAroundTheCut(t *testing.T) {
	for _, query := range approvalUsedQueries {
		if !strings.Contains(query, "FROM main.") {
			t.Errorf("read through the cut: %s", query)
		}
	}
}

func TestUnmarkedMailSQL(t *testing.T) {
	query := unmarkedMailSQL()
	for _, want := range []string{"open_ids", "CROSS JOIN message m", "CROSS JOIN canal c", "k.message_id IS NULL", "m.cree_le>=?"} {
		if !strings.Contains(query, want) {
			t.Errorf("missing %q in %s", want, query)
		}
	}
	for _, status := range OpenMessageStatuses {
		if !strings.Contains(query, "statut='"+status+"'") {
			t.Errorf("missing status %q in %s", status, query)
		}
	}
	for _, forbid := range []string{"main.", "INDEXED BY"} {
		if strings.Contains(query, forbid) {
			t.Errorf("unexpected %q in %s", forbid, query)
		}
	}
}

func TestLot4QueryInvariantsAndReadingConversationIDs(t *testing.T) {
	for _, want := range []string{"m.canal_id=c.id", "m.recu_le IS NOT NULL", "ORDER BY m.recu_le LIMIT 1"} {
		if !strings.Contains(coverageMinReceivedSQL, want) {
			t.Errorf("coverageMinReceivedSQL missing %q: %s", want, coverageMinReceivedSQL)
		}
	}
	for _, forbid := range []string{"main.", "INDEXED BY"} {
		if strings.Contains(coverageMinReceivedSQL, forbid) {
			t.Errorf("coverageMinReceivedSQL unexpected %q: %s", forbid, coverageMinReceivedSQL)
		}
	}
	for _, want := range []string{"FROM canal c CROSS JOIN message m ON m.canal_id=c.id", "+m.emetteur='autrui'"} {
		if !strings.Contains(undecidedGroupsSQL, want) {
			t.Errorf("undecidedGroupsSQL missing %q: %s", want, undecidedGroupsSQL)
		}
	}
	for _, forbid := range []string{"main.canal", "main.message", "INDEXED BY"} {
		if strings.Contains(undecidedGroupsSQL, forbid) {
			t.Errorf("undecidedGroupsSQL unexpected %q: %s", forbid, undecidedGroupsSQL)
		}
	}
	seenQ := seenByConversationSQL(2)
	for _, want := range []string{"FROM message m CROSS JOIN message_statut s ON s.message_id=m.id", "m.canal_id IN (?,?)", "s.statut='clos'", "s.raison=?"} {
		if !strings.Contains(seenQ, want) {
			t.Errorf("seenByConversationSQL missing %q: %s", want, seenQ)
		}
	}
	for _, forbid := range []string{"main.", "INDEXED BY"} {
		if strings.Contains(seenQ, forbid) {
			t.Errorf("seenByConversationSQL unexpected %q: %s", forbid, seenQ)
		}
	}
	c1, c2 := int64(10), int64(20)
	got := readingConversationIDs([]core.ReadingGroup{
		{ConversationID: nil},
		{ConversationID: &c1},
		{ConversationID: &c2},
		{ConversationID: &c1},
	})
	if !slices.Equal(got, []int64{10, 20}) {
		t.Fatalf("readingConversationIDs: got %v, want [10 20]", got)
	}
	if empty := readingConversationIDs(nil); len(empty) != 0 {
		t.Fatalf("readingConversationIDs(nil): got %v", empty)
	}
}
