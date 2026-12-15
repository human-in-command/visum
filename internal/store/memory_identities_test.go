// Unit tests of `person identities`: the by-name set read through the journal and the
// merges, the decisions, the by-name filter, the waiting count and note, and the
// read-only guarantee (confirming or removing writes, and is a later unit).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"
)

// seedIdentities: person 1 with a mail identity attached by name (history line at the same
// instant), a confirmed account identity, and a plain identity attached by identifier.
func seedIdentities(t *testing.T, db *DB) {
	t.Helper()
	insertRow(t, db, "espace",
		Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "espace-test"},
		Field{Name: "nom", Value: "Espace Test"})
	insertRow(t, db, "compte",
		Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "compte-test"},
		Field{Name: "espace_id", Value: int64(1)}, Field{Name: "provider", Value: "demo"})
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	insertRow(t, db, "identite",
		Field{Name: "id", Value: int64(10)}, Field{Name: "personne_id", Value: int64(1)},
		Field{Name: "systeme", Value: "graph"}, Field{Name: "type", Value: "mail"},
		Field{Name: "valeur", Value: "alex@example.test"}, Field{Name: "compte_id", Value: int64(1)},
		Field{Name: "valide_du", Value: "2026-10-16T08:00:00Z"}, Field{Name: "cree_le", Value: "2026-10-16T08:00:01Z"})
	insertRow(t, db, "identite",
		Field{Name: "id", Value: int64(11)}, Field{Name: "personne_id", Value: int64(1)},
		Field{Name: "systeme", Value: "graph"}, Field{Name: "type", Value: "compte_id"},
		Field{Name: "valeur", Value: "acc-carol"}, Field{Name: "valide_du", Value: "2026-10-16T08:00:01Z"},
		Field{Name: "cree_le", Value: "2026-10-16T08:00:01Z"})
	insertRow(t, db, "identite",
		Field{Name: "id", Value: int64(12)}, Field{Name: "personne_id", Value: int64(1)},
		Field{Name: "systeme", Value: "visum"}, Field{Name: "type", Value: "telephone"},
		Field{Name: "valeur", Value: "+33639980102"}, Field{Name: "valide_du", Value: "2026-10-20T08:00:00Z"},
		Field{Name: "cree_le", Value: "2026-10-20T08:00:00Z"})
	// collection attached the mail and the account id by name at 08:00:00
	insertRow(t, db, "historique",
		Field{Name: "table_nom", Value: "personne"}, Field{Name: "ligne_id", Value: int64(1)},
		Field{Name: "champ", Value: "identite_rattachee"}, Field{Name: "apres", Value: "graph:mail"},
		Field{Name: "par", Value: "code"}, Field{Name: "le", Value: "2026-10-16T08:00:00Z"})
	insertRow(t, db, "historique",
		Field{Name: "table_nom", Value: "personne"}, Field{Name: "ligne_id", Value: int64(1)},
		Field{Name: "champ", Value: "identite_rattachee"}, Field{Name: "apres", Value: "graph:aad_id"},
		Field{Name: "par", Value: "code"}, Field{Name: "le", Value: "2026-10-16T08:00:00Z"})
	// the account identity was confirmed; the mail one still waits
	insertRow(t, db, "historique",
		Field{Name: "table_nom", Value: "identite"}, Field{Name: "ligne_id", Value: int64(11)},
		Field{Name: "champ", Value: "lien_par_le_nom"}, Field{Name: "apres", Value: "confirme"},
		Field{Name: "par", Value: "code"}, Field{Name: "le", Value: "2026-10-17T08:00:00Z"})
}

func TestPersonIdentitiesByNameAndDecisions(t *testing.T) {
	db := openTestDB(t)
	seedIdentities(t, db)
	loc := parisLoc(t)
	before := historiqueRows(t, db)

	all, err := db.PersonIdentities(context.Background(), "", false, loc)
	if err != nil {
		t.Fatalf("identities: %v", err)
	}
	if len(all.Identities) != 3 || all.Total != 3 || all.ToConfirm != 1 {
		t.Fatalf("all three, one waiting: %+v", all)
	}
	if all.Note == nil {
		t.Fatal("while one waits, the note stands")
	}
	byID := map[int64]IdentityLine{}
	for _, line := range all.Identities {
		byID[line.ID] = line
	}
	if !byID[10].ByName || byID[10].Confirmed {
		t.Fatalf("the mail waits: %+v", byID[10])
	}
	if !byID[11].ByName || !byID[11].Confirmed {
		t.Fatalf("the legacy aad_id name confirmed: %+v", byID[11])
	}
	if byID[12].ByName {
		t.Fatalf("the phone was attached by number, not by name: %+v", byID[12])
	}
	if byID[10].Account == nil || *byID[10].Account != "compte-test" {
		t.Fatalf("the account slug: %+v", byID[10])
	}
	if byID[10].Person.Slug != "acc-1" {
		t.Fatalf("the person: %+v", byID[10].Person)
	}
	// by-name only keeps the unconfirmed one
	pending, err := db.PersonIdentities(context.Background(), "", true, loc)
	if err != nil || len(pending.Identities) != 1 || pending.Identities[0].ID != 10 {
		t.Fatalf("pending: %+v err=%v", pending, err)
	}
	// scoped to one person; unknown person refused
	scoped, err := db.PersonIdentities(context.Background(), "acc-1", false, loc)
	if err != nil || len(scoped.Identities) != 3 {
		t.Fatalf("scoped: %+v err=%v", scoped, err)
	}
	if _, err := db.PersonIdentities(context.Background(), "Nobody Hereton", false, loc); !errors.Is(err, ErrPersonNotFound) {
		t.Fatalf("an unknown person: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("an identities read writes nothing")
	}
}
