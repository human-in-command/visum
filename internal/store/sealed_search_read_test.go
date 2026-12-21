// Pure SQL-text tests of the search reads hiding derived text of sealed persons (#695, #352): every
// fiche loader, meta object query and filter set carries the matching unsealed condition, with the
// alias its query gives the table. No database is opened.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

// TestSearchFicheSQLCarriesUnsealedConditions checks each fiche loader of the search hides the sealed
// rows of its store.
func TestSearchFicheSQLCarriesUnsealedConditions(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want string
	}{
		{"case documents", searchFicheCaseSQL(), unsealedCaseCondition("d")},
		{"note documents", searchFicheNoteSQL(), unsealedNoteCondition("n")},
		{"journal documents", searchFicheJournalSQL(), unsealedJournalCondition("journal")},
		{"proposal versions", searchProposalVersionsSQL(), unsealedProposalCondition("p")},
		{"person document notes", searchPersonNoteSQL(), unsealedNoteCondition("note")},
		{"person document cases", searchPersonCaseSQL(), unsealedCaseCondition("d")},
	}
	for _, tc := range cases {
		if !strings.Contains(tc.sql, tc.want) {
			t.Errorf("%s: SQL misses the unsealed condition:\n%s", tc.name, tc.sql)
		}
	}
}

// TestSearchMetaObjectSQLHidesSealedNotes checks the note result query hides sealed notes while the
// rule result query stays ungated (owner-authored rules are a documented limit).
func TestSearchMetaObjectSQLHidesSealedNotes(t *testing.T) {
	note := searchMetaObjectSQL("note")
	if !strings.Contains(note, unsealedNoteCondition("note")) {
		t.Errorf("note meta query misses the unsealed condition:\n%s", note)
	}
	rule := searchMetaObjectSQL("rule")
	if strings.Contains(rule, unsealedNoteCondition("note")) {
		t.Errorf("rule meta query must stay ungated:\n%s", rule)
	}
}

// TestSearchEmbeddingSealedExclusionSQL checks the stored vectors of sealed messages, notes, log
// entries, proposals and sealed-only cases stay out of the ranking, and that an asked type which
// never carries sealed text adds no branch.
func TestSearchEmbeddingSealedExclusionSQL(t *testing.T) {
	sealed := searchEmbeddingSealedExclusionSQL(
		[]string{"message", "note", "journal", "proposition", "dossier"})
	for _, want := range []string{
		sealedMessageCondition("sdm"), sealedNoteCondition("sdn"), sealedJournalCondition("sdj"),
		sealedProposalCondition("sdp"), sealedCaseCondition("sdd"),
	} {
		if !strings.Contains(sealed, want) {
			t.Errorf("embedding exclusion misses a sealed condition:\n%s", sealed)
		}
	}
	if !strings.HasPrefix(sealed, " AND NOT (") {
		t.Errorf("embedding exclusion is not a negated disjunction: %q", sealed)
	}
	for _, table := range []string{"objet_table='message'", "objet_table='note'", "objet_table='journal'",
		"objet_table='proposition'", "objet_table='dossier'"} {
		if !strings.Contains(sealed, table) {
			t.Errorf("embedding exclusion misses the branch %s:\n%s", table, sealed)
		}
	}
	if plain := searchEmbeddingSealedExclusionSQL(
		[]string{"personne", "sujet", "rule", "evenement"}); plain != "" {
		t.Errorf("types without sealed text must add no branch, got %q", plain)
	}
}

// TestSearchFilterPersonQueriesHideSealed checks the person filter of `searchFilterSets` admits no
// sealed note and no sealed-only case, and leaves the person, rule and topic branches ungated.
func TestSearchFilterPersonQueriesHideSealed(t *testing.T) {
	queries := searchFilterPersonQueries()
	if !strings.Contains(queries["note"], unsealedNoteCondition("n")) {
		t.Errorf("note filter query misses the unsealed condition:\n%s", queries["note"])
	}
	if !strings.Contains(queries["dossier"], unsealedCaseCondition("d")) {
		t.Errorf("case filter query misses the unsealed condition:\n%s", queries["dossier"])
	}
	for _, table := range []string{"personne", "rule", "sujet"} {
		if strings.Contains(queries[table], "scelle_le") {
			t.Errorf("%s filter query must stay ungated:\n%s", table, queries[table])
		}
	}
}

// TestSearchDatedFilterSealedCondition checks the dated filter tables hide their sealed rows.
func TestSearchDatedFilterSealedCondition(t *testing.T) {
	cases := []struct {
		table string
		want  string
	}{
		{"journal", unsealedJournalCondition("journal")},
		{"proposition", unsealedProposalCondition("proposition")},
	}
	for _, tc := range cases {
		if got := searchDatedFilterSealedCondition(tc.table); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.table, got, tc.want)
		}
	}
	if got := searchDatedFilterSealedCondition("sujet"); got != "" {
		t.Errorf("an undated table must hide nothing, got %q", got)
	}
}
