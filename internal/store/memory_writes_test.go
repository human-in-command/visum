// Unit tests of the person write operations: the exact resolution, the creation with its alias and
// first trust, the alias idempotence and the shared warning, the nature, trust, fact and topic
// writes with their history journal. In-memory databases only, closed at the end of each test.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

// storeOne reads one row back for an assertion, nil when there is none.
func storeOne(t *testing.T, db *DB, query string, args ...any) map[string]any {
	t.Helper()
	var row map[string]any
	err := db.readConn(context.Background(), func(c *sql.Conn) error {
		var err error
		row, err = oneRow(context.Background(), c, query, args...)
		return err
	})
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	return row
}

// storeMany reads the rows of a query back for an assertion.
func storeMany(t *testing.T, db *DB, query string, args ...any) []map[string]any {
	t.Helper()
	var rows []map[string]any
	err := db.readConn(context.Background(), func(c *sql.Conn) error {
		var err error
		rows, err = rowMap(context.Background(), c, query, args...)
		return err
	})
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	return rows
}

func TestResolvePersonWriteFindsByIdSlugAndFuzzy(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	insertRow(t, db, "personne_alias",
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "alias", Value: "Camille"},
		Field{Name: "alias_normalise", Value: "camille"}, Field{Name: "origine", Value: "dictee"})

	byID, err := db.ResolvePersonWrite(ctx, "1")
	if err != nil || byID.ID != 1 {
		t.Fatalf("by id: %+v %v", byID, err)
	}
	if byID.Fuzzy {
		t.Error("an id reference is never fuzzy")
	}
	bySlug, err := db.ResolvePersonWrite(ctx, "camille-dupont")
	if err != nil || bySlug.ID != 1 || bySlug.Fuzzy {
		t.Fatalf("by slug: %+v %v", bySlug, err)
	}
	byName, err := db.ResolvePersonWrite(ctx, "Camille Dupont")
	if err != nil || byName.ID != 1 {
		t.Fatalf("by name: %+v %v", byName, err)
	}
	// A fuzzy reference resolves with its score, so the caller can refuse an approximate match:
	// the alias alone reaches the resolution threshold at a perfect score.
	fuzzy, err := db.ResolvePersonWrite(ctx, "camille")
	if err != nil || fuzzy.ID != 1 {
		t.Fatalf("fuzzy: %+v %v", fuzzy, err)
	}
	if !fuzzy.Fuzzy || fuzzy.Score != 1.0 {
		t.Errorf("a fuzzy resolution carries its score: %+v", fuzzy)
	}
	if _, err := db.ResolvePersonWrite(ctx, "999"); !errors.Is(err, ErrPersonNotFound) {
		t.Errorf("an unknown id: %v", err)
	}
	if _, err := db.ResolvePersonWrite(ctx, ""); !errors.Is(err, ErrPersonNotFound) {
		t.Errorf("an empty reference: %v", err)
	}
}

func TestPersonAddWritesThePersonItsAliasAndItsFirstTrust(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	result, err := db.PersonAdd(ctx, PersonAddInput{
		Name: "Jean Martin", Slug: "jean-martin", By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if result.ID == 0 || result.Slug != "jean-martin" || result.Name != "Jean Martin" {
		t.Fatalf("answer: %+v", result)
	}
	person := storeOne(t, db, "SELECT * FROM personne WHERE slug='jean-martin'")
	if person == nil {
		t.Fatal("the person is missing")
	}
	if rowString(person, "nature") != "humain" {
		t.Errorf("nature: %q", rowString(person, "nature"))
	}
	aliases := storeMany(t, db, "SELECT * FROM personne_alias")
	if len(aliases) != 1 {
		t.Fatalf("aliases: %+v", aliases)
	}
	if rowString(aliases[0], "alias") != "Jean Martin" || rowString(aliases[0], "origine") != "signature" {
		t.Errorf("alias row: %+v", aliases[0])
	}
	confs := storeMany(t, db, "SELECT * FROM confiance WHERE personne_id=?", result.ID)
	if len(confs) != 1 {
		t.Fatalf("trust: %+v", confs)
	}
	if rowString(confs[0], "niveau") != "a_qualifier" || rowString(confs[0], "source") != "suppose" {
		t.Errorf("trust row: %+v", confs[0])
	}
	journal := storeMany(t, db, "SELECT * FROM historique WHERE table_nom='personne' AND ligne_id=? ORDER BY id", result.ID)
	if len(journal) == 0 {
		t.Error("the traced insert journals")
	}
}

func TestPersonAddRefusesATakenSlug(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "jean-martin", "Jean Martin")
	_, err := db.PersonAdd(ctx, PersonAddInput{Name: "Jean Martin", Slug: "jean-martin", By: "assistant"})
	if !errors.Is(err, ErrSlugTaken) {
		t.Fatalf("a taken slug: %v", err)
	}
	people := storeMany(t, db, "SELECT * FROM personne")
	if len(people) != 1 {
		t.Errorf("nothing else was written: %+v", people)
	}
}

func TestPersonAliasAddIsIdempotentAndWarnsWhenShared(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	seedPerson(t, db, 2, "camille-martin", "Camille Martin")

	first, err := db.PersonAliasAdd(ctx, PersonAliasAddInput{
		PersonID: 1, Alias: "Cami", Origin: "dictee", By: "assistant"})
	if err != nil || !first.Created || first.ID == 0 {
		t.Fatalf("first: %+v %v", first, err)
	}
	again, err := db.PersonAliasAdd(ctx, PersonAliasAddInput{
		PersonID: 1, Alias: "cami", Origin: "dictee", By: "assistant"})
	if err != nil || again.Created {
		t.Fatalf("the same normalized alias changes nothing: %+v %v", again, err)
	}
	shared, err := db.PersonAliasesShared(ctx, "camille", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(shared) != 0 {
		t.Errorf("nothing shared yet: %v", shared)
	}
	if _, err := db.PersonAliasAdd(ctx, PersonAliasAddInput{
		PersonID: 2, Alias: "Camille", Origin: "dictee", By: "assistant"}); err != nil {
		t.Fatal(err)
	}
	shared, err = db.PersonAliasesShared(ctx, "camille", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(shared) != 1 || shared[0] != "camille-martin" {
		t.Errorf("shared slugs: %v", shared)
	}
}

func TestPersonNatureSetChangesOnlyWhatDiffers(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "robotic", "Robotic")
	changed, err := db.PersonNatureSet(ctx, 1, "machine", 0, "assistant")
	if err != nil || len(changed) != 1 || changed[0] != "nature" {
		t.Fatalf("change: %v %v", changed, err)
	}
	changed, err = db.PersonNatureSet(ctx, 1, "machine", 0, "assistant")
	if err != nil || len(changed) != 0 {
		t.Fatalf("the same nature changes nothing: %v %v", changed, err)
	}
}

func TestPersonTrustSetVersionsAndFollowsTheApproval(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	id, created, err := db.PersonTrustSet(ctx, 1, "haute", strPtr("owner word"), 0, "assistant", "2026-12-17T10:00:00Z")
	if err != nil || !created || id == 0 {
		t.Fatalf("first: %d %v %v", id, created, err)
	}
	row := storeOne(t, db, "SELECT * FROM confiance WHERE id=?", id)
	if rowString(row, "source") != "suppose" {
		t.Errorf("without approval the source is presumed: %q", rowString(row, "source"))
	}
	id2, created2, err := db.PersonTrustSet(ctx, 1, "haute", strPtr("owner word"), 0, "assistant", "2026-12-17T11:00:00Z")
	if err != nil || created2 || id2 != id {
		t.Fatalf("the same level writes nothing new: %d %v %v", id2, created2, err)
	}
	id3, created3, err := db.PersonTrustSet(ctx, 1, "moyenne", strPtr("lowered"), 0, "assistant", "2026-12-17T12:00:00Z")
	if err != nil || !created3 || id3 == id {
		t.Fatalf("a new level versions: %d %v %v", id3, created3, err)
	}
	previous := storeOne(t, db, "SELECT * FROM confiance WHERE id=?", id)
	if previous["valide_au"] == nil {
		t.Error("the old version is closed")
	}
}

func TestPersonFactSetVersionsByAttribute(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	id, created, err := db.PersonFactSet(ctx, 1, "fonction", "Directrice", "observe", nil, 0, "assistant", "2026-12-17T10:00:00Z")
	if err != nil || !created || id == 0 {
		t.Fatalf("first: %d %v %v", id, created, err)
	}
	other, _, err := db.PersonFactSet(ctx, 1, "organisation", "Exemple", "observe", nil, 0, "assistant", "2026-12-17T10:00:00Z")
	if err != nil || other == id {
		t.Fatalf("another attribute is another key: %d %v", other, err)
	}
	again, createdAgain, err := db.PersonFactSet(ctx, 1, "fonction", "Directrice", "observe", nil, 0, "assistant", "2026-12-17T11:00:00Z")
	if err != nil || createdAgain || again != id {
		t.Fatalf("the same fact changes nothing: %d %v %v", again, createdAgain, err)
	}
	newer, createdNewer, err := db.PersonFactSet(ctx, 1, "fonction", "Directrice adjointe", "observe", nil, 0, "assistant", "2026-12-17T12:00:00Z")
	if err != nil || !createdNewer || newer == id {
		t.Fatalf("a new value versions: %d %v %v", newer, createdNewer, err)
	}
}

func TestTopicFindExactRefusesWhatItDoesNotKnow(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"})
	ref, err := db.TopicFindExact(ctx, "1")
	if err != nil || ref.ID != 1 || ref.Slug != "budget" {
		t.Fatalf("by id: %+v %v", ref, err)
	}
	ref, err = db.TopicFindExact(ctx, "budget")
	if err != nil || ref.ID != 1 {
		t.Fatalf("by slug: %+v %v", ref, err)
	}
	if _, err := db.TopicFindExact(ctx, "inconnu"); !errors.Is(err, ErrTopicNotFound) {
		t.Errorf("an unknown topic: %v", err)
	}
}

func TestPersonTopicLinkVersionsAndRemoves(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"})

	linked, err := db.PersonTopicLink(ctx, PersonTopicLinkInput{
		PersonID: 1, TopicID: 1, Role: strPtr("pilote"), Source: "suppose", By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || !linked.Created || linked.ID == 0 || linked.HadLink {
		t.Fatalf("link: %+v %v", linked, err)
	}
	linked2, err := db.PersonTopicLink(ctx, PersonTopicLinkInput{
		PersonID: 1, TopicID: 1, Role: strPtr("pilote"), Source: "suppose", By: "assistant", Now: "2026-12-17T11:00:00Z"})
	if err != nil || linked2.Created || linked2.ID != linked.ID {
		t.Fatalf("the same link changes nothing: %+v %v", linked2, err)
	}
	removed, err := db.PersonTopicLink(ctx, PersonTopicLinkInput{
		PersonID: 1, TopicID: 1, Remove: true, By: "assistant", Now: "2026-12-17T12:00:00Z"})
	if err != nil || !removed.HadLink || !removed.Removed {
		t.Fatalf("remove: %+v %v", removed, err)
	}
	closed := storeOne(t, db, "SELECT * FROM personne_sujet WHERE id=?", linked.ID)
	if closed["valide_au"] == nil {
		t.Error("the link is closed")
	}
	journal := storeMany(t, db,
		"SELECT * FROM historique WHERE table_nom='personne_sujet' AND ligne_id=? AND champ='retire'", linked.ID)
	if len(journal) != 1 {
		t.Errorf("the removal is journaled: %+v", journal)
	}
	again, err := db.PersonTopicLink(ctx, PersonTopicLinkInput{
		PersonID: 1, TopicID: 1, Remove: true, By: "assistant", Now: "2026-12-17T13:00:00Z"})
	if err != nil || again.HadLink {
		t.Fatalf("removing twice answers nothing: %+v %v", again, err)
	}
}
