//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func insertRow(t *testing.T, db *DB, table string, fields ...Field) int64 {
	t.Helper()
	id, err := db.Insert(context.Background(), table, "code", 0, false, fields...)
	if err != nil {
		t.Fatalf("insert into %s: %v", table, err)
	}
	return id
}

func parisLoc(t *testing.T) *time.Location {
	t.Helper()
	loc, err := core.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("zone: %v", err)
	}
	return loc
}

func seedPerson(t *testing.T, db *DB, id int64, slug, name string) int64 {
	t.Helper()
	got := insertRow(t, db, "personne",
		Field{Name: "id", Value: id}, Field{Name: "slug", Value: slug}, Field{Name: "nom", Value: name})
	if got != id {
		t.Fatalf("person id: got %d want %d", got, id)
	}
	return id
}

func seedCardPerson(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	seedPerson(t, db, 2, "acc-2", "Blair Sample")
	insertRow(t, db, "personne_alias",
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "alias", Value: "M. Example"},
		Field{Name: "alias_normalise", Value: "m example"})
	insertRow(t, db, "identite",
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "mail"}, Field{Name: "valeur", Value: "alex@example.test"},
		Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	f1 := insertRow(t, db, "fait_personne",
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "attribut", Value: "fonction"},
		Field{Name: "valeur", Value: "Analyst"}, Field{Name: "source", Value: "observe"},
		Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"}, Field{Name: "valide_au", Value: "2026-02-01T08:00:00Z"})
	f2 := insertRow(t, db, "fait_personne",
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "attribut", Value: "fonction"},
		Field{Name: "valeur", Value: "Lead"}, Field{Name: "source", Value: "observe"},
		Field{Name: "valide_du", Value: "2026-02-01T08:00:00Z"}, Field{Name: "valide_au", Value: "2026-03-01T08:00:00Z"},
		Field{Name: "remplace_id", Value: f1})
	insertRow(t, db, "fait_personne",
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "attribut", Value: "fonction"},
		Field{Name: "valeur", Value: "Director"}, Field{Name: "source", Value: "dit_titulaire"},
		Field{Name: "valide_du", Value: "2026-03-01T08:00:00Z"}, Field{Name: "remplace_id", Value: f2})
	c1 := insertRow(t, db, "confiance",
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "niveau", Value: "a_qualifier"},
		Field{Name: "source", Value: "suppose"}, Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"},
		Field{Name: "valide_au", Value: "2026-02-01T08:00:00Z"})
	c2 := insertRow(t, db, "confiance",
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "niveau", Value: "moyenne"},
		Field{Name: "source", Value: "suppose"}, Field{Name: "valide_du", Value: "2026-02-01T08:00:00Z"},
		Field{Name: "valide_au", Value: "2026-03-01T08:00:00Z"}, Field{Name: "remplace_id", Value: c1})
	insertRow(t, db, "confiance",
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "niveau", Value: "haute"},
		Field{Name: "source", Value: "suppose"}, Field{Name: "valide_du", Value: "2026-03-01T08:00:00Z"},
		Field{Name: "remplace_id", Value: c2})
	insertRow(t, db, "relation",
		Field{Name: "de_personne_id", Value: int64(1)}, Field{Name: "vers_personne_id", Value: int64(2)},
		Field{Name: "type", Value: "manager_de"}, Field{Name: "source", Value: "observe"},
		Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	sid := insertRow(t, db, "sujet", Field{Name: "slug", Value: "sujet-test"}, Field{Name: "libelle", Value: "Sujet Test"})
	insertRow(t, db, "personne_sujet",
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "sujet_id", Value: sid},
		Field{Name: "role", Value: "lead"}, Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	insertRow(t, db, "note",
		Field{Name: "objet_table", Value: "personne"}, Field{Name: "objet_id", Value: int64(1)},
		Field{Name: "texte", Value: "Prefers short answers."}, Field{Name: "auteur", Value: "assistant"},
		Field{Name: "valide_du", Value: "2026-01-05T08:00:00Z"})
	_ = ctx
}

func historiqueRows(t *testing.T, db *DB) int64 {
	t.Helper()
	return scalar(t, db, "SELECT COUNT(*) FROM historique")
}

func TestPersonSearchScoresAndGuards(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedPerson(t, db, 2, "acc-2", "Blair Sample")
	loc := parisLoc(t)
	before := historiqueRows(t, db)

	if _, err := db.PersonSearch(context.Background(), "  ", nil, loc); !errors.Is(err, ErrEmptySearch) {
		t.Fatalf("an empty search is refused: %v", err)
	}
	result, err := db.PersonSearch(context.Background(), "Alex", nil, loc)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(result.Results) != 1 || result.Results[0].ID != 1 || result.Results[0].Score < 0.9 {
		t.Fatalf("one strong hit: %+v", result.Results)
	}
	result, err = db.PersonSearch(context.Background(), "Exampel", nil, loc)
	if err != nil || len(result.Results) != 1 || result.Results[0].ID != 1 {
		t.Fatalf("a typo still finds the person: %+v err=%v", result.Results, err)
	}
	result, err = db.PersonSearch(context.Background(), "Example", nil, loc)
	if err != nil || len(result.Results) == 0 || result.Results[0].ID != 1 {
		t.Fatalf("the shared word finds acc-1 first: %+v err=%v", result.Results, err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a search writes nothing")
	}
}

func TestPersonShowResolutions(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedCardPerson(t, db)
	loc := parisLoc(t)
	before := historiqueRows(t, db)

	byID, err := db.PersonShow(context.Background(), "1", loc)
	if err != nil || byID.Profile.Slug != "acc-1" || byID.ResolutionNote != "" {
		t.Fatalf("by id: %+v err=%v", byID.Profile, err)
	}
	bySlug, err := db.PersonShow(context.Background(), "acc-1", loc)
	if err != nil || bySlug.Profile.ID != 1 {
		t.Fatalf("by slug: %+v err=%v", bySlug.Profile, err)
	}
	byName, err := db.PersonShow(context.Background(), "Alex Example", loc)
	if err != nil || byName.Profile.ID != 1 {
		t.Fatalf("by name: %+v err=%v", byName.Profile, err)
	}
	fuzzy, err := db.PersonShow(context.Background(), "Alex Exampel", loc)
	if err != nil || fuzzy.Profile.ID != 1 || fuzzy.ResolutionNote == "" {
		t.Fatalf("fuzzy resolution with its note: %+v err=%v", fuzzy, err)
	}
	if _, err := db.PersonShow(context.Background(), "999", loc); !errors.Is(err, ErrPersonNotFound) {
		t.Fatalf("a missing numeric id: %v", err)
	}
	if _, err := db.PersonShow(context.Background(), "Nobody Hereton", loc); !errors.Is(err, ErrPersonNotFound) {
		t.Fatalf("an unknown name: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a show writes nothing")
	}
}

func TestPersonShowAmbiguousRefuses(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedPerson(t, db, 3, "acc-3", "Alex Example")
	_, err := db.PersonShow(context.Background(), "Alex", nil)
	if !errors.Is(err, ErrAmbiguousPerson) {
		t.Fatalf("two Alex Example refuse: %v", err)
	}
	one, err := db.PersonShow(context.Background(), "acc-3", nil)
	if err != nil || one.Profile.ID != 3 {
		t.Fatalf("the slug disambiguates: %+v err=%v", one.Profile, err)
	}
}

func TestPersonShowCardContents(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedCardPerson(t, db)
	loc := parisLoc(t)
	show, err := db.PersonShow(context.Background(), "acc-1", loc)
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	p := show.Profile
	if len(p.Aliases) != 1 || p.Aliases[0] != "M. Example" {
		t.Fatalf("aliases: %v", p.Aliases)
	}
	if len(p.Identities) != 1 || p.Identities[0].Value != "alex@example.test" || p.Identities[0].Account != nil {
		t.Fatalf("identities: %+v", p.Identities)
	}
	if len(p.CurrentFacts) != 1 || p.CurrentFacts[0].Value != "Director" || len(p.FactHistory) != 2 {
		t.Fatalf("facts current/history: %+v / %v", p.CurrentFacts, p.FactHistory)
	}
	if p.Trust == nil || p.Trust.Level != "haute" || len(p.TrustHistory) != 2 {
		t.Fatalf("trust: %+v history %v", p.Trust, p.TrustHistory)
	}
	if len(p.Relations) != 1 || p.Relations[0].FromName != "Alex Example" || p.Relations[0].ToName != "Blair Sample" {
		t.Fatalf("relations: %+v", p.Relations)
	}
	if len(p.Topics) != 1 || p.Topics[0].Slug != "sujet-test" {
		t.Fatalf("topics: %+v", p.Topics)
	}
	if len(p.Notes) != 1 || p.Notes[0].Text != "Prefers short answers." {
		t.Fatalf("notes: %+v", p.Notes)
	}
	if p.Notes[0].From == nil || *p.Notes[0].From != "2026-01-05T09:00+01:00" {
		t.Fatalf("the note date renders locally: %v", p.Notes[0].From)
	}
}

func TestPersonHistoryMarkers(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedCardPerson(t, db)
	before := historiqueRows(t, db)

	markers, err := db.PersonHistoryMarkers(context.Background(), []int64{1}, nil)
	if err != nil {
		t.Fatalf("markers: %v", err)
	}
	got := markers[1]
	if got["trust"] != "v3 (n-1: medium, n-2: to_qualify)" {
		t.Fatalf("trust marker: %q", got["trust"])
	}
	if got["function"] != "v3 (n-1: Lead, n-2: Analyst)" {
		t.Fatalf("function marker: %q", got["function"])
	}
	only, err := db.PersonHistoryMarkers(context.Background(), []int64{1}, []string{"organisation"})
	if err != nil || only[1]["function"] != "" || only[1]["trust"] == "" {
		t.Fatalf("filtered markers: %v err=%v", only, err)
	}
	none, err := db.PersonHistoryMarkers(context.Background(), []int64{1}, []string{})
	if err != nil || none[1]["function"] != "" {
		t.Fatalf("no fact read: %v err=%v", none, err)
	}
	if markers, err := db.PersonHistoryMarkers(context.Background(), nil, nil); err != nil || len(markers) != 0 {
		t.Fatalf("no person, no marker: %v err=%v", markers, err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("markers write nothing")
	}
}

func TestPersonLastInteractionExprSharedWithSearchMeta(t *testing.T) {
	want := "SELECT p.nom," +
		" (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='fonction' AND f.valide_au IS NULL) AS fonction," +
		" (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='organisation' AND f.valide_au IS NULL) AS organisation," +
		" (SELECT MAX(le) FROM (SELECT le FROM journal WHERE personne_id=p.id AND type='interaction'" +
		" UNION ALL SELECT j.le FROM journal_personne jp JOIN journal j ON j.id=jp.journal_id WHERE jp.personne_id=p.id" +
		" UNION ALL SELECT recu_le FROM message WHERE auteur_personne_id=p.id AND p.scelle_le IS NULL" +
		" AND COALESCE(emetteur,'') NOT IN ('assistant','assistant_presume'))) AS derniere_interaction" +
		" FROM personne p WHERE p.id=? AND p.archive_le IS NULL"
	if searchMetaPersonSQL != want {
		t.Fatalf("searchMetaPersonSQL drifted:\ngot:  %s\nwant: %s", searchMetaPersonSQL, want)
	}
	expr := personLastInteractionExpr("?", "")
	if expr == "" || expr[0] != '(' {
		t.Fatalf("unexpected expr: %q", expr)
	}
}

func TestUnsealedPersonIDsSkipsSealed(t *testing.T) {
	got := unsealedPersonIDs([]int64{1, 2, 3, 4}, map[int64]bool{2: true, 4: true})
	if len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Fatalf("unsealed: got %v want [1 3]", got)
	}
	empty := unsealedPersonIDs([]int64{2, 4}, map[int64]bool{2: true, 4: true})
	if len(empty) != 0 {
		t.Fatalf("all sealed: got %v want empty", empty)
	}
}

func TestFirstPersonFactPicksFirstMatchingAttribute(t *testing.T) {
	facts := []core.PersonFact{
		{Attribute: "organisation", Value: "FirstOrg"},
		{Attribute: "fonction", Value: "Lead"},
		{Attribute: "fonction", Value: "Duplicate"},
	}
	if got := firstPersonFact(facts, "fonction"); got != "Lead" {
		t.Fatalf("fonction: got %q want Lead", got)
	}
	if got := firstPersonFact(facts, "organisation"); got != "FirstOrg" {
		t.Fatalf("organisation: got %q want FirstOrg", got)
	}
	if got := firstPersonFact(facts, "missing"); got != "" {
		t.Fatalf("missing: got %q want empty", got)
	}
}

func TestKeyPeopleSQLUsesUnprefixedTablesAndStableOrder(t *testing.T) {
	sqlText := keyPeopleSQL()
	for _, forbidden := range []string{"main.", "v_index", "v_derniere_interaction"} {
		if strings.Contains(sqlText, forbidden) {
			t.Errorf("keyPeopleSQL must not contain %q", forbidden)
		}
	}
	for _, required := range []string{
		"+auteur_personne_id",
		lastInteractionMessageFilter,
		"ORDER BY dossiers_ouverts DESC, a_repondre DESC, derniere_interaction DESC, p.id ASC",
		"ORDER BY r.dossiers_ouverts DESC, r.a_repondre DESC, r.derniere_interaction DESC, r.personne_id ASC",
	} {
		if !strings.Contains(sqlText, required) {
			t.Errorf("keyPeopleSQL missing %q", required)
		}
	}
}
