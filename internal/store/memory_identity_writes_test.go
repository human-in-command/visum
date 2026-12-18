// Unit tests of the identifier writes: the phone attachment (idempotent, refused when another
// person holds the number), the by-name choices, the confirmation and the unlinking with their
// journal and the detached chat member. In-memory databases only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"
)

// seedIdentity writes one current identity of a person and the history line by which collection
// attached it: the person line, the `graph:<type>` value, at the identity's own instant.
func seedIdentity(t *testing.T, db *DB, id, personID int64, kind, value, at string) {
	t.Helper()
	insertRow(t, db, "identite",
		Field{Name: "id", Value: id}, Field{Name: "personne_id", Value: personID},
		Field{Name: "systeme", Value: "m365"}, Field{Name: "type", Value: kind},
		Field{Name: "valeur", Value: value}, Field{Name: "valide_du", Value: at},
		Field{Name: "cree_le", Value: at})
	insertRow(t, db, "historique",
		Field{Name: "table_nom", Value: "personne"}, Field{Name: "ligne_id", Value: personID},
		Field{Name: "champ", Value: "identite_rattachee"}, Field{Name: "apres", Value: "graph:" + kind},
		Field{Name: "le", Value: at}, Field{Name: "par", Value: "code"})
}

func TestIdentityAddAttachesAPhoneIdempotently(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")

	first, err := db.IdentityAdd(ctx, IdentityAddInput{
		PersonID: 1, Number: "+33123456789", By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || !first.Created || first.ID == 0 || first.System != "visum" {
		t.Fatalf("first: %+v %v", first, err)
	}
	again, err := db.IdentityAdd(ctx, IdentityAddInput{
		PersonID: 1, Number: "+33123456789", By: "assistant", Now: "2026-12-17T11:00:00Z"})
	if err != nil || !again.Existed || again.Created || again.ID != first.ID {
		t.Fatalf("the same person holds it already: %+v %v", again, err)
	}
	identities := storeMany(t, db, "SELECT * FROM identite")
	if len(identities) != 1 {
		t.Fatalf("one identity only: %+v", identities)
	}
}

func TestIdentityAddRefusesANumberAnotherPersonHolds(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	seedPerson(t, db, 2, "jean-martin", "Jean Martin")
	if _, err := db.IdentityAdd(ctx, IdentityAddInput{
		PersonID: 1, Number: "+33123456789", By: "assistant", Now: "2026-12-17T10:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	_, err := db.IdentityAdd(ctx, IdentityAddInput{
		PersonID: 2, Number: "+33123456789", By: "assistant", Now: "2026-12-17T11:00:00Z"})
	var taken *PhoneTakenError
	if !errors.As(err, &taken) || taken.PersonID != 1 || taken.IdentityID == 0 {
		t.Fatalf("the number is taken: %v", err)
	}
	name, err := db.PersonName(ctx, taken.PersonID)
	if err != nil || name != "Camille Dupont" {
		t.Fatalf("the holder: %q %v", name, err)
	}
}

func TestIdentityChoicesNeedNameLinkedIdentities(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	seedIdentity(t, db, 10, 1, "mail", "camille@exemple.test", "2026-12-01T10:00:00Z")
	insertRow(t, db, "identite",
		Field{Name: "id", Value: int64(11)}, Field{Name: "personne_id", Value: int64(1)},
		Field{Name: "systeme", Value: "m365"}, Field{Name: "type", Value: "compte_id"},
		Field{Name: "valeur", Value: "account-11"}, Field{Name: "valide_du", Value: "2026-12-01T10:00:00Z"})

	choices, err := db.IdentityChoices(ctx, []string{"10"})
	if err != nil || len(choices) != 1 || choices[0].ID != 10 {
		t.Fatalf("the name-linked identity: %+v %v", choices, err)
	}
	choices, err = db.IdentityChoices(ctx, []string{"#10"})
	if err != nil || len(choices) != 1 || choices[0].ID != 10 {
		t.Fatalf("the reference with its hash: %+v %v", choices, err)
	}
	if _, err := db.IdentityChoices(ctx, []string{"11"}); err == nil {
		t.Error("an identity not linked by name alone is refused")
	} else {
		var notByName *IdentityNotByNameError
		if !errors.As(err, &notByName) || notByName.Ref != "11" {
			t.Errorf("the refusal carries the reference: %v", err)
		}
	}
	if _, err := db.IdentityChoices(ctx, []string{"999"}); err == nil {
		t.Error("an unknown identity is refused")
	}
}

func TestIdentityConfirmDecisionsAndUnlinkClosesAndDetaches(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	seedIdentity(t, db, 10, 1, "mail", "camille@exemple.test", "2026-12-01T10:00:00Z")
	insertRow(t, db, "canal", Field{Name: "id", Value: int64(1)},
		Field{Name: "systeme", Value: "m365"}, Field{Name: "type", Value: "chat_1a1"},
		Field{Name: "ref_externe", Value: "chat-1"}, Field{Name: "titre", Value: "Chat"})
	insertRow(t, db, "canal_membre",
		Field{Name: "id", Value: int64(20)}, Field{Name: "canal_id", Value: int64(1)},
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "mail", Value: "Camille@Exemple.Test"})

	if waiting, err := db.IdentitiesWaiting(ctx); err != nil || waiting != 1 {
		t.Fatalf("one identity waits: %d %v", waiting, err)
	}
	choices, err := db.IdentityChoices(ctx, []string{"10"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.IdentityConfirm(ctx, choices, "assistant"); err != nil {
		t.Fatal(err)
	}
	if waiting, err := db.IdentitiesWaiting(ctx); err != nil || waiting != 0 {
		t.Fatalf("the confirmation counts: %d %v", waiting, err)
	}
	decisions := storeMany(t, db,
		"SELECT * FROM historique WHERE table_nom='identite' AND champ='lien_par_le_nom' ORDER BY id")
	if len(decisions) != 1 || decisions[0]["apres"] != "confirme" {
		t.Fatalf("the decision is journaled: %+v", decisions)
	}

	unlink, err := db.IdentityChoices(ctx, []string{"10"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.IdentityUnlink(ctx, unlink, "assistant", "2026-12-17T10:00:00Z"); err != nil {
		t.Fatal(err)
	}
	closed := storeOne(t, db, "SELECT * FROM identite WHERE id=10")
	if closed == nil || closed["valide_au"] == nil {
		t.Fatal("the identity is closed")
	}
	member := storeOne(t, db, "SELECT * FROM canal_membre WHERE id=20")
	if member == nil || member["personne_id"] != nil {
		t.Fatalf("the chat member is detached: %+v", member)
	}
	journal := storeMany(t, db,
		"SELECT * FROM historique WHERE table_nom='identite' AND ligne_id=10 ORDER BY id")
	if len(journal) != 3 {
		t.Errorf("the confirmation, the closure and the removal are journaled: %+v", journal)
	}
}
