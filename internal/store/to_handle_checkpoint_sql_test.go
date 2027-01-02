//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
	"time"
)

func TestSuitesSQLDrivesFromHistoriqueWithoutMainPrefix(t *testing.T) {
	for _, want := range []string{
		"WITH latest_suite(ligne_id, max_id) AS MATERIALIZED",
		"FROM historique",
		"WHERE table_nom='message' AND champ='suite'",
		"CROSS JOIN historique h ON h.id=ls.max_id",
		"CROSS JOIN message m ON m.id=ls.ligne_id",
		unsealedMessageCondition("m"),
		unsealedJournalCondition("j"),
	} {
		if !strings.Contains(suitesSQL, want) {
			t.Errorf("suitesSQL missing %q", want)
		}
	}
	stripped := strings.ReplaceAll(strings.ReplaceAll(suitesSQL, unsealedMessageCondition("m"), ""), unsealedJournalCondition("j"), "")
	if strings.Contains(stripped, "main.") {
		t.Errorf("suitesSQL must not prefix reach tables with main.: %s", stripped)
	}
}

func TestDueTriageSQLDropsEnvoye(t *testing.T) {
	sqlText := dueTriageSQL()
	if !strings.Contains(sqlText, "m.statut IN ('a_repondre','propose')") {
		t.Errorf("dueTriageSQL should restrict status to a_repondre and propose: %s", sqlText)
	}
	if strings.Contains(sqlText, "'envoye'") {
		t.Errorf("dueTriageSQL must not read envoye rows: %s", sqlText)
	}
	if !strings.Contains(sqlText, unsealedMessageCondition("m")) {
		t.Errorf("dueTriageSQL misses unsealed condition: %s", sqlText)
	}
}

func TestCheckpointSQLBuildersUseIndexedPredicates(t *testing.T) {
	fu := checkpointFollowUpsDueSQL()
	fuStripped := strings.ReplaceAll(fu, unsealedMessageCondition("m"), "")
	if !strings.Contains(fuStripped, "m.statut IN ('nouveau','a_lire','a_repondre','propose')") {
		t.Errorf("checkpointFollowUpsDueSQL missing open status IN list: %s", fuStripped)
	}
	if strings.Contains(fuStripped, "NOT IN") {
		t.Errorf("checkpointFollowUpsDueSQL must not use NOT IN: %s", fuStripped)
	}
	if !strings.Contains(fu, unsealedMessageCondition("m")) {
		t.Errorf("checkpointFollowUpsDueSQL misses unsealed condition: %s", fu)
	}

	cc := checkpointCaseChannelsSQL(3)
	if !strings.Contains(cc, "m.dossier_id IS NOT NULL AND m.dossier_id IN (?,?,?)") {
		t.Errorf("checkpointCaseChannelsSQL missing partial-index predicate: %s", cc)
	}
	if !strings.Contains(cc, unsealedMessageCondition("m")) {
		t.Errorf("checkpointCaseChannelsSQL misses unsealed condition: %s", cc)
	}

	nw := checkpointWindowNewMessagesSQL(2)
	if nw != "SELECT id FROM main.message WHERE id IN (?,?) AND passe_id>? AND (?=0 OR passe_id<=?)" {
		t.Errorf("unexpected checkpointWindowNewMessagesSQL: %s", nw)
	}
}

func TestPairMessageIDsDeduplicatesInOrder(t *testing.T) {
	pairs := []TriagePair{
		{Message: TriageRow{ID: 10}},
		{Message: TriageRow{ID: 20}},
		{Message: TriageRow{ID: 10}},
		{Message: TriageRow{ID: 30}},
	}
	got := pairMessageIDs(pairs)
	if len(got) != 3 || got[0] != 10 || got[1] != 20 || got[2] != 30 {
		t.Fatalf("pairMessageIDs: got %v want [10 20 30]", got)
	}
}

func TestCountFilteredSuitesRespectsKeepAndWindow(t *testing.T) {
	c1, c2 := int64(1), int64(2)
	suites := []dueSuiteRow{
		{entry: SuiteEntry{MessageID: 1}, channel: &c1, dueISO: "2027-01-02T08:00:00Z"},
		{entry: SuiteEntry{MessageID: 2}, channel: &c2, dueISO: "2027-01-02T08:00:00Z"},
		{entry: SuiteEntry{MessageID: 3}, channel: &c1, dueISO: "2027-01-02T05:00:00Z"},
	}
	if got := countFilteredSuites(suites, nil, nil); got != 3 {
		t.Fatalf("unfiltered: got %d want 3", got)
	}
	keepC1 := func(ch *int64) bool { return ch != nil && *ch == 1 }
	if got := countFilteredSuites(suites, keepC1, nil); got != 2 {
		t.Fatalf("keepC1: got %d want 2", got)
	}
	sinceAt := time.Date(2027, 1, 2, 6, 0, 0, 0, time.UTC)
	win := &checkpointWindow{sinceAt: sinceAt}
	if got := countFilteredSuites(suites, keepC1, win); got != 1 {
		t.Fatalf("keepC1+window: got %d want 1", got)
	}
}
