// Unit tests of the group writes: the creation with its journal and its first members, the
// membership changes with their closures and their history, and the context the approval gate
// reads. In-memory databases only, closed at the end of each test.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"
)

func TestCaseGroupAddCreatesTheGroupItsJournalAndItsMembers(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	seedPerson(t, db, 2, "jean-martin", "Jean Martin")

	profile, err := db.GroupAdd(ctx, GroupAddInput{
		Name: "Fixture Team", Slug: "fixture-team", PeopleIDs: []int64{1, 2},
		By: "assistant", Now: "2026-12-17T10:00:00Z", Loc: nil})
	if err != nil || profile.ID == 0 || profile.Slug != "fixture-team" || profile.Name != "Fixture Team" {
		t.Fatalf("add: %+v %v", profile, err)
	}
	if len(profile.Members) != 2 {
		t.Fatalf("the card carries the members: %+v", profile.Members)
	}
	// The group is journaled, the members joined with their history.
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='groupe'"); n != 2 {
		t.Errorf("the group is journaled: %d", n)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='groupe_membre' AND champ='membre'"); n != 2 {
		t.Errorf("the memberships are journaled: %d", n)
	}
	row := storeOne(t, db, "SELECT * FROM groupe_membre WHERE groupe_id=? AND personne_id=1", profile.ID)
	if row == nil || row["valide_du"] != "2026-12-17T10:00:00Z" || row["valide_au"] != nil {
		t.Errorf("the membership stands: %+v", row)
	}
}

func TestGroupAddRefusesATakenSlug(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "groupe", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "fx-delivery"}, Field{Name: "nom", Value: "Fixture delivery"})
	if _, err := db.GroupAdd(ctx, GroupAddInput{
		Name: "Fixture delivery", Slug: "fx-delivery", By: "assistant", Now: "2026-12-17T10:00:00Z"}); !errors.Is(err, ErrGroupSlugTaken) {
		t.Errorf("a taken slug: %v", err)
	}
}

func TestGroupMemberAddsRemovesAndNoticesTheNoops(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	seedPerson(t, db, 2, "jean-martin", "Jean Martin")
	insertRow(t, db, "groupe", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "fx-delivery"}, Field{Name: "nom", Value: "Fixture delivery"})

	added, err := db.GroupMember(ctx, GroupMemberInput{
		GroupRef: "fx-delivery", PeopleIDs: []int64{1}, By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || !added.Changed || len(added.Profile.Members) != 1 {
		t.Fatalf("the addition: %+v %v", added, err)
	}
	// The same person again changes nothing.
	again, err := db.GroupMember(ctx, GroupMemberInput{
		GroupRef: "1", PeopleIDs: []int64{1}, By: "assistant", Now: "2026-12-17T11:00:00Z"})
	if err != nil || again.Changed {
		t.Fatalf("the noop addition: %+v %v", again, err)
	}
	removed, err := db.GroupMember(ctx, GroupMemberInput{
		GroupRef: "fx-delivery", PeopleIDs: []int64{1, 2}, Remove: true, By: "titulaire", Now: "2026-12-17T12:00:00Z"})
	if err != nil || !removed.Changed || len(removed.Profile.Members) != 0 {
		t.Fatalf("the removal: %+v %v", removed, err)
	}
	closed := storeOne(t, db, "SELECT valide_au FROM groupe_membre WHERE groupe_id=1 AND personne_id=1")
	if closed["valide_au"] != "2026-12-17T12:00:00Z" {
		t.Errorf("the membership closed: %+v", closed)
	}
	journal := storeOne(t, db, "SELECT avant, apres FROM historique WHERE table_nom='groupe_membre' AND champ='membre' ORDER BY id DESC LIMIT 1")
	if journal["apres"] != nil {
		t.Errorf("the removal journals its person: %+v", journal)
	}
	// Removing someone who is not in changes nothing.
	noop, err := db.GroupMember(ctx, GroupMemberInput{
		GroupRef: "fx-delivery", PeopleIDs: []int64{9}, Remove: true, By: "assistant", Now: "2026-12-17T13:00:00Z"})
	if err != nil || noop.Changed {
		t.Fatalf("the noop removal: %+v %v", noop, err)
	}
}

func TestGroupContextReadsTheMembersAndTheUsages(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	insertRow(t, db, "groupe", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "fx-delivery"}, Field{Name: "nom", Value: "Fixture delivery"})
	insertRow(t, db, "groupe_membre", Field{Name: "groupe_id", Value: int64(1)},
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "valide_du", Value: "2026-12-01T00:00:00Z"})
	insertRow(t, db, "regle_mode", Field{Name: "groupe_id", Value: int64(1)}, Field{Name: "envoi", Value: "auto"})

	info, err := db.GroupContext(ctx, "fx-delivery", "2026-12-17T10:00:00Z")
	if err != nil || info.ID != 1 || info.Name != "Fixture delivery" {
		t.Fatalf("the context: %+v %v", info, err)
	}
	if len(info.Members) != 1 {
		t.Errorf("the members: %+v", info.Members)
	}
	lienID, ok := info.Members[1]
	if !ok || lienID == 0 {
		t.Errorf("the member line id: %+v", info.Members)
	}
	if len(info.Usages) != 1 || info.Usages[0].Send != "auto" || info.Usages[0].Mandate != nil {
		t.Errorf("the usages: %+v", info.Usages)
	}
	if _, err := db.GroupContext(ctx, "nope", "2026-12-17T10:00:00Z"); !errors.Is(err, ErrGroupNotFound) {
		t.Errorf("an unknown group: %v", err)
	}
}
