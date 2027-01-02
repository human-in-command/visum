package store

import (
	"database/sql"
	"strings"
	"testing"
)

func TestWelcomeKeyPeopleSQLFragments(t *testing.T) {
	for _, tc := range []struct {
		name     string
		query    string
		required []string
	}{
		{
			name:  "priority",
			query: priorityKeyPeopleSQL(),
			required: []string{
				"+auteur_personne_id",
				"d.etat NOT IN ('clos','abandonne')",
				"p.archive_le IS NULL AND p.nom IS NOT NULL AND p.est_titulaire<>1 AND p.scelle_le IS NULL",
				"ORDER BY dossiers_ouverts DESC, a_repondre DESC, p.id ASC",
			},
		},
		{
			name:  "last_interactions",
			query: keyPeopleLastInteractionsSQL(3),
			required: []string{
				"WHERE auteur_personne_id IN (?,?,?)",
				lastInteractionMessageFilter,
				"WHERE personne_id IN (?,?,?) AND type='interaction'",
				"WHERE jp.personne_id IN (?,?,?)",
			},
		},
		{
			name:  "facts",
			query: keyPeopleFactsSQL(2),
			required: []string{
				"FROM personne p WHERE p.id IN (?,?)",
				"f.attribut='fonction'",
				"f.attribut='organisation'",
				"FROM confiance c",
			},
		},
	} {
		for _, forbidden := range []string{"main.", "v_index", "v_derniere_interaction"} {
			if strings.Contains(tc.query, forbidden) {
				t.Errorf("%s SQL must not contain %q", tc.name, forbidden)
			}
		}
		for _, req := range tc.required {
			if !strings.Contains(tc.query, req) {
				t.Errorf("%s SQL missing %q", tc.name, req)
			}
		}
	}
}

func TestPruneAndSortKeyPeopleRows(t *testing.T) {
	rows := []keyPersonRow{
		{id: 10, openCases: 2, toReply: 1, lastInt: sql.NullString{String: "2026-12-01T00:00:00Z", Valid: true}},
		{id: 20, openCases: 1, toReply: 0, lastInt: sql.NullString{Valid: false}},
		{id: 21, openCases: 1, toReply: 0, lastInt: sql.NullString{String: "", Valid: true}},
		{id: 22, openCases: 1, toReply: 0, lastInt: sql.NullString{String: "2026-12-20T00:00:00Z", Valid: true}},
		{id: 23, openCases: 1, toReply: 0, lastInt: sql.NullString{String: "2026-12-20T00:00:00Z", Valid: true}},
		{id: 30, openCases: 0, toReply: 5, lastInt: sql.NullString{String: "2027-01-01T00:00:00Z", Valid: true}},
	}
	pruned := prunePriorityKeyPeople(rows, 2)
	if len(pruned) != 5 {
		t.Fatalf("prunePriorityKeyPeople kept %d rows, want 5 (1 above + 4 tied at boundary)", len(pruned))
	}
	sortKeyPeopleRows(pruned)
	gotIDs := make([]int64, len(pruned))
	for i, r := range pruned {
		gotIDs[i] = r.id
	}
	wantIDs := []int64{10, 22, 23, 21, 20}
	for i := range wantIDs {
		if gotIDs[i] != wantIDs[i] {
			t.Fatalf("sorted order mismatch: got %v want %v", gotIDs, wantIDs)
		}
	}
}

func TestExchangeBatchAndEchoSQL(t *testing.T) {
	batch := exchangeEntriesBatchSQL(3)
	if strings.Contains(batch, "main.") {
		t.Errorf("exchangeEntriesBatchSQL must not use main.: %s", batch)
	}
	for _, req := range []string{"FROM message m JOIN canal c ON c.id=m.canal_id", "WHERE m.id IN (?,?,?)"} {
		if !strings.Contains(batch, req) {
			t.Errorf("exchangeEntriesBatchSQL missing %q: %s", req, batch)
		}
	}

	echo := messageEchoCandidatesSQL(3)
	for _, forbidden := range []string{"main.canal", "main.message"} {
		if strings.Contains(echo, forbidden) {
			t.Errorf("messageEchoCandidatesSQL must not use %s: %s", forbidden, echo)
		}
	}
	for _, req := range []string{
		"FROM canal c CROSS JOIN message m ON m.canal_id=c.id",
		"WHERE c.type IN (?,?,?)",
		"m.recu_le BETWEEN ? AND ?",
	} {
		if !strings.Contains(echo, req) {
			t.Errorf("messageEchoCandidatesSQL missing %q: %s", req, echo)
		}
	}
}
