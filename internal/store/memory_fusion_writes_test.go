//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func fusionTestTranslator(t *testing.T) *core.Translator {
	t.Helper()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func seedMergePerson(t *testing.T, db *DB, keepID, absorbedID int64) {
	t.Helper()
	seedPerson(t, db, keepID, "keep-person", "Kept Person")
	seedPerson(t, db, absorbedID, "gone-person", "Gone Person")
	at := "2026-10-01T10:00:00Z"
	insertRow(t, db, "identite", Field{Name: "id", Value: int64(10)},
		Field{Name: "personne_id", Value: keepID}, Field{Name: "systeme", Value: "m365"},
		Field{Name: "type", Value: "mail"}, Field{Name: "valeur", Value: "keep@exemple.test"},
		Field{Name: "valide_du", Value: at})
	insertRow(t, db, "identite", Field{Name: "id", Value: int64(11)},
		Field{Name: "personne_id", Value: absorbedID}, Field{Name: "systeme", Value: "m365"},
		Field{Name: "type", Value: "mail"}, Field{Name: "valeur", Value: "gone@exemple.test"},
		Field{Name: "valide_du", Value: at})
	insertRow(t, db, "identite", Field{Name: "id", Value: int64(12)},
		Field{Name: "personne_id", Value: keepID}, Field{Name: "systeme", Value: "m365"},
		Field{Name: "type", Value: "mail"}, Field{Name: "valeur", Value: "shared@exemple.test"},
		Field{Name: "valide_du", Value: at})
	insertRow(t, db, "identite", Field{Name: "id", Value: int64(13)},
		Field{Name: "personne_id", Value: absorbedID}, Field{Name: "systeme", Value: "m365"},
		Field{Name: "type", Value: "mail"}, Field{Name: "valeur", Value: "SHARED@exemple.test"},
		Field{Name: "valide_du", Value: at})
	insertRow(t, db, "fait_personne", Field{Name: "id", Value: int64(20)},
		Field{Name: "personne_id", Value: absorbedID}, Field{Name: "attribut", Value: "fonction"},
		Field{Name: "valeur", Value: "manager"}, Field{Name: "source", Value: "observe"},
		Field{Name: "valide_du", Value: at})
	insertRow(t, db, "personne_alias", Field{Name: "id", Value: int64(30)},
		Field{Name: "personne_id", Value: absorbedID}, Field{Name: "alias", Value: "Gone P."},
		Field{Name: "alias_normalise", Value: "gone p."}, Field{Name: "origine", Value: "import"})
	insertRow(t, db, "note", Field{Name: "id", Value: int64(40)},
		Field{Name: "objet_table", Value: "personne"}, Field{Name: "objet_id", Value: absorbedID},
		Field{Name: "texte", Value: "A note about the gone person."}, Field{Name: "valide_du", Value: at})
}

func TestFusionCoverageAcceptsTheLatestSchema(t *testing.T) {
	db := openTestDB(t)
	uncovered, err := db.FusionCoverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(uncovered) != 0 {
		t.Fatalf("the latest schema is covered by the merge: %v", uncovered)
	}
}

func TestMergePersonMovesClosesAndRecords(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedMergePerson(t, db, 1, 2)
	tr := fusionTestTranslator(t)

	result, err := db.MergePerson(ctx, MergePersonInput{
		GardeID: 1, AbsorbeID: 2, By: "titulaire", Now: "2026-12-17T10:00:00Z"}, tr)
	if err != nil {
		t.Fatal(err)
	}
	if result.FusionID == nil || *result.FusionID == 0 {
		t.Fatalf("the merge is recorded: %+v", result)
	}
	absorbed := storeOne(t, db, "SELECT * FROM personne WHERE id=2")
	if absorbed == nil || absorbed["archive_le"] == nil || absorbed["fusionnee_dans_id"] != int64(1) {
		t.Fatalf("the absorbed is archived and merged: %+v", absorbed)
	}
	for _, id := range []int64{11, 13} {
		row := storeOne(t, db, "SELECT * FROM identite WHERE id=?", id)
		if row == nil || row["personne_id"] != int64(1) {
			t.Errorf("identite %d moved to the kept: %+v", id, row)
		}
	}
	closed := storeOne(t, db, "SELECT * FROM identite WHERE id=13")
	if closed["valide_au"] != "2026-12-17T10:00:00Z" {
		t.Errorf("the shared identifier closed at the merge: %+v", closed)
	}
	fact := storeOne(t, db, "SELECT * FROM fait_personne WHERE id=20")
	if fact == nil || fact["personne_id"] != int64(1) {
		t.Errorf("the fact moved: %+v", fact)
	}
	alias := storeOne(t, db, "SELECT * FROM personne_alias WHERE id=30")
	if alias == nil || alias["personne_id"] != int64(1) {
		t.Errorf("the alias moved: %+v", alias)
	}
	note := storeOne(t, db, "SELECT * FROM note WHERE id=40")
	if note == nil || note["objet_id"] != int64(1) {
		t.Errorf("the note moved: %+v", note)
	}
	aliases := storeMany(t, db, "SELECT * FROM personne_alias WHERE personne_id=1 ORDER BY id")
	if len(aliases) != 2 {
		t.Fatalf("the kept person carries two aliases: %+v", aliases)
	}
	journal := storeMany(t, db,
		"SELECT * FROM historique WHERE table_nom='identite' AND ligne_id=13 ORDER BY id")
	if len(journal) != 2 {
		t.Fatalf("the closure leaves two lines: %+v", journal)
	}
	if journal[0]["champ"] != "valide_au" || journal[1]["champ"] != "fermee_par" {
		t.Errorf("the closure journals: %v %v", journal[0]["champ"], journal[1]["champ"])
	}
	record := storeOne(t, db, "SELECT * FROM fusion_personne WHERE id=?", *result.FusionID)
	if record == nil || record["garde_id"] != int64(1) || record["absorbe_id"] != int64(2) ||
		record["par"] != "titulaire" || record["a_sec"] != int64(0) {
		t.Fatalf("the record: %+v", record)
	}
	var stored map[string]any
	if err := json.Unmarshal([]byte(record["deplacements"].(string)), &stored); err != nil {
		t.Fatalf("the stored plan is JSON: %v", err)
	}
	actions, _ := stored["actions"].(map[string]any)
	if _, ok := actions["identite.personne_id"]; !ok {
		t.Errorf("the stored plan carries the identifiers: %v", stored["actions"])
	}
	if _, ok := stored["comptes_avant"].(map[string]any); !ok {
		t.Errorf("the stored plan carries the counts: %v", stored)
	}
	if result.Garde.Name != "Kept Person" || result.Absorbe.Slug != "gone-person" ||
		result.Absorbe.Nature != "humain" {
		t.Errorf("the briefs: %+v %+v", result.Garde, result.Absorbe)
	}
	if len(result.Conflicts) != 1 || result.Conflicts[0].ID != 13 || result.Conflicts[0].Action != "fermer" {
		t.Errorf("the single conflict is the shared identifier: %v", result.Conflicts)
	}
	if len(result.AliasAdded) != 1 {
		t.Errorf("the name becomes an alias (the slug normalizes alike): %v", result.AliasAdded)
	}
	before, _ := result.Before.Get("identite.personne_id")
	after, _ := result.After.Get("identite.personne_id")
	if before.Kind != core.ValueObject || after.Kind != core.ValueObject {
		t.Errorf("the reference counts: %v %v", before, after)
	}
}

func TestMergePersonDryRunWritesNothing(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedMergePerson(t, db, 1, 2)
	tr := fusionTestTranslator(t)

	result, err := db.MergePerson(ctx, MergePersonInput{
		GardeID: 1, AbsorbeID: 2, DryRun: true, By: "titulaire", Now: "2026-12-17T10:00:00Z"}, tr)
	if err != nil {
		t.Fatal(err)
	}
	if result.FusionID != nil || !result.DryRun {
		t.Fatalf("the dry run records nothing: %+v", result)
	}
	absorbed := storeOne(t, db, "SELECT * FROM personne WHERE id=2")
	if absorbed["archive_le"] != nil || absorbed["fusionnee_dans_id"] != nil {
		t.Errorf("the absorbed stands: %+v", absorbed)
	}
	identite := storeOne(t, db, "SELECT * FROM identite WHERE id=13")
	if identite == nil || identite["personne_id"] != int64(2) || identite["valide_au"] != nil {
		t.Errorf("the shared identifier stands: %+v", identite)
	}
	counts := storeMany(t, db, "SELECT * FROM fusion_personne")
	if len(counts) != 0 {
		t.Errorf("no record: %+v", counts)
	}
	if len(result.Conflicts) != 1 {
		t.Errorf("the plan was computed anyway: %v", result.Conflicts)
	}
}

func TestMergePreviewRendersTheStoredRecord(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedMergePerson(t, db, 1, 2)
	tr := fusionTestTranslator(t)
	loc := parisLoc(t)

	merged, err := db.MergePerson(ctx, MergePersonInput{
		GardeID: 1, AbsorbeID: 2, By: "titulaire", Now: "2026-12-17T10:00:00Z"}, tr)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := db.MergePreview(ctx, "1", false, loc)
	if err != nil {
		t.Fatal(err)
	}
	if preview.FusionID != *merged.FusionID || preview.By != "titulaire" || preview.DryRun {
		t.Errorf("the record: %+v", preview)
	}
	if preview.Garde == nil || preview.Garde.Name != "Kept Person" ||
		preview.Absorbe == nil || preview.Absorbe.Slug != "gone-person" {
		t.Errorf("the briefs: %+v %+v", preview.Garde, preview.Absorbe)
	}
	if len(preview.AliasAdded) != 1 || preview.AliasAdded[0] != "Gone Person" {
		t.Errorf("the new aliases: %v", preview.AliasAdded)
	}
	identite, ok := preview.Actions.Get("identite.personne_id")
	if !ok || identite.Kind != core.ValueObject {
		t.Fatalf("the actions carry the table: %v", preview.Actions.Keys())
	}
	reported, _ := identite.Object.Get("reporter")
	if reported.Kind != core.ValueInt || reported.Int != 1 {
		t.Errorf("the postponed are counted: %v", reported)
	}
	whole, err := db.MergePreview(ctx, "1", true, loc)
	if err != nil {
		t.Fatal(err)
	}
	identite, _ = whole.Actions.Get("identite.personne_id")
	reported, _ = identite.Object.Get("reporter")
	if reported.Kind != core.ValueList || len(reported.List) != 1 || reported.List[0].Int != 11 {
		t.Errorf("--ids lists them whole: %v", reported)
	}
	if _, err := db.MergePreview(ctx, "abc", false, loc); !errors.Is(err, ErrMergeIDNotNumeric) {
		t.Errorf("a non-numeric id: %v", err)
	}
	if _, err := db.MergePreview(ctx, "99", false, loc); !errors.Is(err, ErrMergeNotFound) {
		t.Errorf("an unknown record: %v", err)
	}
}

func TestMergePreviewReadsARecordWrittenInAnyKeyOrder(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "keep-person", "Kept Person")
	seedPerson(t, db, 2, "gone-person", "Gone Person")
	stored := `{"comptes_apres": {"identite.personne_id": {"garde": 2, "absorbe": 0}},` +
		`"actions": {"note.objet_id": {"reporter": [40]}, "identite.personne_id": {"fermer": [{"id": 13, "raison": "merge"}], "reporter": [11]}},` +
		`"categorie_reprise": null, "comptes_avant": {"identite.personne_id": {"garde": 1, "absorbe": 2}},` +
		`"alias_ajoutes": [{"alias": "Gone Person", "alias_normalise": "gone person", "origine": "import"}]}`
	insertRow(t, db, "fusion_personne", Field{Name: "id", Value: int64(7)},
		Field{Name: "garde_id", Value: int64(1)}, Field{Name: "absorbe_id", Value: int64(2)},
		Field{Name: "par", Value: "titulaire"}, Field{Name: "a_sec", Value: int64(1)},
		Field{Name: "deplacements", Value: stored})

	preview, err := db.MergePreview(context.Background(), "7", false, parisLoc(t))
	if err != nil {
		t.Fatal(err)
	}
	keys := preview.Actions.Keys()
	if len(keys) != 2 || keys[0] != "note.objet_id" || keys[1] != "identite.personne_id" {
		t.Fatalf("the stored key order is kept: %v", keys)
	}
	inner, _ := preview.Actions.Get("identite.personne_id")
	innerKeys := inner.Object.Keys()
	if len(innerKeys) != 2 || innerKeys[0] != "fermer" || innerKeys[1] != "reporter" {
		t.Errorf("the inner key order is kept: %v", innerKeys)
	}
	closing, _ := inner.Object.Get("fermer")
	if closing.Kind != core.ValueList || closing.List[0].Object.Len() != 2 {
		t.Errorf("the closing keeps its reason: %v", closing)
	}
	if !preview.DryRun {
		t.Errorf("the record says a dry run: %v", preview.DryRun)
	}
	if preview.Before.Kind != core.ValueObject || preview.After.Kind != core.ValueObject {
		t.Errorf("the counts before and after are objects: %v %v", preview.Before, preview.After)
	}
}

func TestDistinctPersonsDismissesThePairOnce(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 3, "camille-dupont", "Camille Dupont")
	seedPerson(t, db, 1, "nadia-essai", "Nadia Essai")

	result, err := db.DistinctPersons(ctx, 3, 1, "titulaire")
	if err != nil {
		t.Fatal(err)
	}
	if result.Already || result.Persons[0].Name != "Camille Dupont" || result.Persons[1].Name != "Nadia Essai" {
		t.Fatalf("the answer keeps the given order: %+v", result)
	}
	pairs := storeMany(t, db, "SELECT * FROM personne_distincte")
	if len(pairs) != 1 || pairs[0]["personne_a_id"] != int64(1) || pairs[0]["personne_b_id"] != int64(3) ||
		pairs[0]["par"] != "titulaire" {
		t.Fatalf("the pair is stored in order: %+v", pairs)
	}
	again, err := db.DistinctPersons(ctx, 1, 3, "titulaire")
	if err != nil {
		t.Fatal(err)
	}
	if !again.Already {
		t.Errorf("the second gesture changes nothing: %+v", again)
	}
	pairs = storeMany(t, db, "SELECT * FROM personne_distincte")
	if len(pairs) != 1 {
		t.Errorf("the pair is stored once: %+v", pairs)
	}
}

func TestPersonDuplicatesSuggestsAndOrdersTheGestures(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "sam-same-one", "Sam Same")
	seedPerson(t, db, 2, "sam-same-two", "Sam Same")
	seedPerson(t, db, 3, "other-person", "Other Person")
	tr := fusionTestTranslator(t)

	result, err := db.PersonDuplicates(ctx, 30, tr)
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 1 || result.Shown != 1 || len(result.Candidates) != 1 {
		t.Fatalf("one candidate: %+v", result)
	}
	candidate := result.Candidates[0]
	if candidate.A.Name != "Sam Same" || candidate.B.Slug != "sam-same-two" || !candidate.SameNature {
		t.Errorf("the pair: %+v", candidate)
	}
	if len(candidate.Reasons) != 1 || candidate.Reasons[0] != "nom_identique: sam same" {
		t.Errorf("the reason: %v", candidate.Reasons)
	}
	if candidate.MergeCmd != "visum person merge 1 2" {
		t.Errorf("the merge gesture: %q", candidate.MergeCmd)
	}
	if candidate.DistinctCmd != "visum person distinct 1 2" {
		t.Errorf("the distinct gesture: %q", candidate.DistinctCmd)
	}
	if result.Note == "" {
		t.Error("the note stands")
	}
	if _, err := db.DistinctPersons(ctx, 1, 2, "titulaire"); err != nil {
		t.Fatal(err)
	}
	after, err := db.PersonDuplicates(ctx, 30, tr)
	if err != nil {
		t.Fatal(err)
	}
	if after.Total != 0 {
		t.Errorf("the dismissed pair is gone: %+v", after)
	}
	seedPerson(t, db, 4, "lee-same", "Lee Same")
	seedPerson(t, db, 5, "lee-same-two", "Lee Same")
	limited, err := db.PersonDuplicates(ctx, 1, tr)
	if err != nil {
		t.Fatal(err)
	}
	if limited.Total != 1 || limited.Shown != 1 || len(limited.Candidates) != 1 {
		t.Errorf("the limit: %+v", limited)
	}
	defaulted, err := db.PersonDuplicates(ctx, 0, tr)
	if err != nil {
		t.Fatal(err)
	}
	if defaulted.Shown != 1 {
		t.Errorf("a zero limit means the default: %+v", defaulted)
	}
}

func TestMergePersonCoveredByAModeAsksForApproval(t *testing.T) {
	cases := map[string]func(t *testing.T, db *DB){
		"person line": func(t *testing.T, db *DB) {
			insertRow(t, db, "regle_mode", Field{Name: "personne_id", Value: int64(2)},
				Field{Name: "envoi", Value: "auto"})
		},
		"group line": func(t *testing.T, db *DB) {
			insertRow(t, db, "groupe", Field{Name: "id", Value: int64(50)},
				Field{Name: "slug", Value: "team"}, Field{Name: "nom", Value: "Team"})
			insertRow(t, db, "groupe_membre", Field{Name: "groupe_id", Value: int64(50)},
				Field{Name: "personne_id", Value: int64(1)}, Field{Name: "valide_du", Value: "2026-10-01T10:00:00Z"})
			insertRow(t, db, "regle_mode", Field{Name: "groupe_id", Value: int64(50)},
				Field{Name: "envoi", Value: "proposition"})
		},
	}
	for name, seed := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			db := openTestDB(t)
			seedMergePerson(t, db, 1, 2)
			seed(t, db)
			tr := fusionTestTranslator(t)
			in := MergePersonInput{GardeID: 1, AbsorbeID: 2, By: "titulaire", Now: "2026-12-17T10:00:00Z"}

			_, err := db.MergePerson(ctx, in, tr)
			var refused *core.RefusalsError
			if !errors.As(err, &refused) || refused.Refusals[0].Code != "parole_absente" {
				t.Fatalf("an approval is asked: %v", err)
			}
			if row := storeOne(t, db, "SELECT * FROM personne WHERE id=2"); row["fusionnee_dans_id"] != nil {
				t.Errorf("nothing merged: %+v", row)
			}
			dry := in
			dry.DryRun = true
			if _, err := db.MergePerson(ctx, dry, tr); err != nil {
				t.Errorf("a dry run asks nothing: %v", err)
			}
			in.ParoleID, err = db.DeclareApproval(ctx, "agreed in the test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.MergePerson(ctx, in, tr); err != nil {
				t.Errorf("with the approval: %v", err)
			}
		})
	}
}
