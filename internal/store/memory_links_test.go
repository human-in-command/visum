// Unit tests of `link search`: value and substring matching with LIKE escaping, the
// object caption, the case complements, the ticket log complement, the documented-system
// refusal, and the read-only guarantee.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"
)

func seedLinks(t *testing.T, db *DB) {
	t.Helper()
	seedCase(t, db, 5, "First case", "ouvert", "")
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	insertRow(t, db, "lien",
		Field{Name: "id", Value: int64(1)}, Field{Name: "objet_table", Value: "dossier"},
		Field{Name: "objet_id", Value: int64(5)}, Field{Name: "systeme", Value: "tracker"},
		Field{Name: "type", Value: "ticket"}, Field{Name: "valeur", Value: "PROJ-42"},
		Field{Name: "libelle", Value: "Ticket forty-two"})
	insertRow(t, db, "lien",
		Field{Name: "id", Value: int64(2)}, Field{Name: "objet_table", Value: "personne"},
		Field{Name: "objet_id", Value: int64(1)}, Field{Name: "systeme", Value: "tracker"},
		Field{Name: "type", Value: "ref"}, Field{Name: "valeur", Value: "PROJ-42-extra"})
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(10)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:10"},
		Field{Name: "titre", Value: "Chat Ten"})
	insertRow(t, db, "message",
		Field{Name: "id", Value: int64(20)}, Field{Name: "canal_id", Value: int64(10)},
		Field{Name: "recu_le", Value: "2026-10-02T09:00:00Z"}, Field{Name: "objet", Value: "Kickoff"},
		Field{Name: "statut", Value: "a_lire"}, Field{Name: "dossier_id", Value: int64(5)})
	insertRow(t, db, "journal",
		Field{Name: "le", Value: "2026-10-03T09:00:00Z"}, Field{Name: "type", Value: "operation"},
		Field{Name: "titre", Value: "Case step"}, Field{Name: "dossier_id", Value: int64(5)})
	insertRow(t, db, "journal",
		Field{Name: "le", Value: "2026-10-04T09:00:00Z"}, Field{Name: "type", Value: "operation"},
		Field{Name: "titre", Value: "Ticket note"}, Field{Name: "ticket", Value: "PROJ-42"})
}

func TestLinkSearchExactSubstringAndComplements(t *testing.T) {
	db := openTestDB(t)
	seedLinks(t, db)
	loc := parisLoc(t)
	before := historiqueRows(t, db)

	found, err := db.LinkSearch(context.Background(), "tracker", "PROJ-42", []string{"demo"}, loc)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	// the exact value and the containing value both answer, oldest link first
	if len(found.Links) != 2 || found.Links[0].Object != "dossier:5" {
		t.Fatalf("links: %+v", found.Links)
	}
	if found.Links[0].ObjectCaption == nil || *found.Links[0].ObjectCaption != "First case" {
		t.Fatalf("the case caption: %+v", found.Links[0])
	}
	if found.Links[1].ObjectCaption == nil || *found.Links[1].ObjectCaption != "Alex Example" {
		t.Fatalf("the person caption: %+v", found.Links[1])
	}
	// complements of the linked case, then the ticket log line
	if len(found.Messages) != 1 || found.Messages[0].Subject == nil || *found.Messages[0].Subject != "Kickoff" {
		t.Fatalf("messages: %+v", found.Messages)
	}
	if len(found.Log) != 2 {
		t.Fatalf("case log then ticket log: %+v", found.Log)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a link search writes nothing")
	}
}

func TestLinkSearchRefusalsAndEscaping(t *testing.T) {
	db := openTestDB(t)
	seedLinks(t, db)
	if _, err := db.LinkSearch(context.Background(), "unknown-sys", "PROJ-42", []string{"demo"}, nil); !errors.Is(err, ErrUnknownLinkSystem) {
		t.Fatalf("an undocumented system: %v", err)
	}
	if _, err := db.LinkSearch(context.Background(), "tracker", "  ", []string{"demo"}, nil); !errors.Is(err, ErrEmptyLinkValue) {
		t.Fatalf("an empty value: %v", err)
	}
	// a LIKE wildcard in the value matches literally: nothing holds PROJ%42
	found, err := db.LinkSearch(context.Background(), "tracker", "PROJ%42", []string{"demo"}, nil)
	if err != nil || len(found.Links) != 0 {
		t.Fatalf("the wildcard is escaped: %+v err=%v", found.Links, err)
	}
	// a fixed system with no connector list still validates
	found, err = db.LinkSearch(context.Background(), "web", "nothing", nil, nil)
	if err != nil || len(found.Links) != 0 {
		t.Fatalf("a fixed system: %+v err=%v", found.Links, err)
	}
}
