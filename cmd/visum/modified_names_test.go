package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// TestModifiedFieldsHaveEnglishKeys fails when a column a `modified` list can report has no English key in
// names.json: the public answer would then carry a French name. Pure: the catalogue is embedded.
func TestModifiedFieldsHaveEnglishKeys(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	// The stored names of `topic set` and `message qualify`; slug and source are English already.
	stored := []string{"libelle", "perimetre", "projet_tracker", "mots_cles", "depot_id", "rang", "raison", //nolint:misspell // internal names, as stored
		"parole_id", "slug", "source", "sujet_id", "sujet_source", "dossier_id", "echeance_relance", "statut"}
	english := map[string]bool{"slug": true, "source": true}
	for _, name := range stored {
		got := tr.Name(core.CategoryKeys, name)
		if got == name && !english[name] {
			t.Errorf("modified field %q has no English key in names.json", name)
		}
	}
}
