// Unit tests of the case reads and the group reads: the listing filters and cutoff, the
// full case card, group listing and card with mandates, rules and trace, refusals, and the
// read-only guarantee.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"
)

func seedCase(t *testing.T, db *DB, id int64, title, state, deadline string) {
	t.Helper()
	fields := []Field{
		{Name: "id", Value: id}, {Name: "titre", Value: title}, {Name: "etat", Value: state},
		{Name: "ouvert_le", Value: "2026-10-01T08:00:00Z"},
	}
	if deadline != "" {
		fields = append(fields, Field{Name: "echeance", Value: deadline})
	}
	if state == "clos" {
		fields = append(fields, Field{Name: "clos_le", Value: "2026-10-10T08:00:00Z"})
	}
	insertRow(t, db, "dossier", fields...)
}

func TestCaseListFiltersAndCutoff(t *testing.T) {
	db := openTestDB(t)
	seedCase(t, db, 1, "First case", "ouvert", "2026-11-01T09:00:00Z")
	seedCase(t, db, 2, "Beta case", "attente_titulaire", "")
	seedCase(t, db, 3, "Gamma case", "clos", "")
	loc := parisLoc(t)
	before := historiqueRows(t, db)

	open, err := db.CaseList(context.Background(), CaseListOptions{Location: loc})
	if err != nil || len(open.Cases) != 2 || open.Total != 2 || open.Truncated {
		t.Fatalf("open cases by default: %+v err=%v", open, err)
	}
	// deadline first, no deadline last
	if open.Cases[0].ID != 1 || open.Cases[1].ID != 2 {
		t.Fatalf("order: %+v", open.Cases)
	}
	if open.Cases[0].Deadline == nil || *open.Cases[0].Deadline != "2026-11-01T10:00+01:00" {
		t.Fatalf("the deadline renders locally: %v", open.Cases[0].Deadline)
	}
	all, err := db.CaseList(context.Background(), CaseListOptions{All: true})
	if err != nil || len(all.Cases) != 3 {
		t.Fatalf("all: %+v err=%v", all, err)
	}
	closed, err := db.CaseList(context.Background(), CaseListOptions{State: "clos"})
	if err != nil || len(closed.Cases) != 1 || closed.Cases[0].ID != 3 {
		t.Fatalf("by state: %+v err=%v", closed, err)
	}
	one := 1
	warned := ""
	cut, err := db.CaseList(context.Background(), CaseListOptions{All: true, Limit: &one, Warn: func(msg string) { warned = msg }})
	if err != nil || len(cut.Cases) != 1 || cut.Total != 3 || !cut.Truncated || warned == "" {
		t.Fatalf("cut listing: %+v warned=%q err=%v", cut, warned, err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a case list writes nothing")
	}
}

func TestCaseShowCardAndRefusal(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	sid := insertRow(t, db, "sujet", Field{Name: "slug", Value: "sujet-test"}, Field{Name: "libelle", Value: "Sujet Test"})
	seedCase(t, db, 5, "First case", "ouvert", "2026-11-01T09:00:00Z")
	if _, err := db.Update(context.Background(), "dossier", 5, "code", 0,
		Field{Name: "sujet_id", Value: sid}); err != nil {
		t.Fatalf("attach the topic: %v", err)
	}
	insertRow(t, db, "dossier_etat",
		Field{Name: "dossier_id", Value: int64(5)}, Field{Name: "etat", Value: "ouvert"},
		Field{Name: "le", Value: "2026-10-01T08:00:00Z"}, Field{Name: "par", Value: "assistant"},
		Field{Name: "raison", Value: "ouverture"})
	insertRow(t, db, "dossier_personne",
		Field{Name: "dossier_id", Value: int64(5)}, Field{Name: "personne_id", Value: int64(1)},
		Field{Name: "role", Value: "lead"})
	insertRow(t, db, "lien",
		Field{Name: "objet_table", Value: "dossier"}, Field{Name: "objet_id", Value: int64(5)},
		Field{Name: "systeme", Value: "tracker"}, Field{Name: "type", Value: "ticket"},
		Field{Name: "valeur", Value: "PROJ-7"}, Field{Name: "libelle", Value: "Ticket seven"})
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(10)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:10"},
		Field{Name: "titre", Value: "Chat Ten"})
	insertRow(t, db, "message",
		Field{Name: "id", Value: int64(20)}, Field{Name: "canal_id", Value: int64(10)},
		Field{Name: "auteur_personne_id", Value: int64(1)}, Field{Name: "auteur_nom", Value: "Alex Example"},
		Field{Name: "recu_le", Value: "2026-10-02T09:00:00Z"}, Field{Name: "objet", Value: "Kickoff"},
		Field{Name: "statut", Value: "a_lire"}, Field{Name: "dossier_id", Value: int64(5)})
	insertRow(t, db, "note",
		Field{Name: "objet_table", Value: "dossier"}, Field{Name: "objet_id", Value: int64(5)},
		Field{Name: "texte", Value: "Watch the deadline."}, Field{Name: "auteur", Value: "assistant"},
		Field{Name: "valide_du", Value: "2026-10-02T08:00:00Z"})
	loc := parisLoc(t)
	before := historiqueRows(t, db)

	show, err := db.CaseShow(context.Background(), 5, loc)
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if show.Title != "First case" || show.Topic == nil || show.Topic.Slug != "sujet-test" {
		t.Fatalf("card head: %+v", show)
	}
	if len(show.States) != 1 || show.States[0].State != "ouvert" || show.States[0].By != "assistant" {
		t.Fatalf("states: %+v", show.States)
	}
	if len(show.People) != 1 || show.People[0].Slug != "acc-1" {
		t.Fatalf("people: %+v", show.People)
	}
	if len(show.Links) != 1 || show.Links[0].Value != "PROJ-7" {
		t.Fatalf("links: %+v", show.Links)
	}
	if len(show.Messages) != 1 || show.Messages[0].Subject == nil || *show.Messages[0].Subject != "Kickoff" {
		t.Fatalf("messages: %+v", show.Messages)
	}
	if len(show.Notes) != 1 || show.Notes[0].Text != "Watch the deadline." {
		t.Fatalf("notes: %+v", show.Notes)
	}
	if _, err := db.CaseShow(context.Background(), 999, loc); !errors.Is(err, ErrCaseNotFound) {
		t.Fatalf("a missing case: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a case show writes nothing")
	}
}

func TestGroupListAndShow(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedPerson(t, db, 2, "acc-2", "Blair Sample")
	gid := insertRow(t, db, "groupe",
		Field{Name: "id", Value: int64(7)}, Field{Name: "slug", Value: "groupe-test"},
		Field{Name: "nom", Value: "Groupe Test"})
	memberID := insertRow(t, db, "groupe_membre",
		Field{Name: "groupe_id", Value: gid}, Field{Name: "personne_id", Value: int64(1)},
		Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	insertRow(t, db, "groupe_membre",
		Field{Name: "groupe_id", Value: gid}, Field{Name: "personne_id", Value: int64(2)},
		Field{Name: "valide_du", Value: "2026-01-02T08:00:00Z"})
	insertRow(t, db, "mandat",
		Field{Name: "id", Value: int64(3)}, Field{Name: "titre", Value: "Test mandate"},
		Field{Name: "origine", Value: "titulaire"}, Field{Name: "etat", Value: "actif"})
	insertRow(t, db, "regle_mode",
		Field{Name: "groupe_id", Value: gid}, Field{Name: "mandat_id", Value: int64(3)},
		Field{Name: "envoi", Value: "auto"}, Field{Name: "marque", Value: "marquee"})
	// a system row and an expired mandate row: only the live ones count
	insertRow(t, db, "regle_mode",
		Field{Name: "groupe_id", Value: gid}, Field{Name: "envoi", Value: "proposition"},
		Field{Name: "marque", Value: "marquee"})
	insertRow(t, db, "mandat",
		Field{Name: "id", Value: int64(4)}, Field{Name: "titre", Value: "Old mandate"},
		Field{Name: "origine", Value: "titulaire"}, Field{Name: "etat", Value: "expire"})
	insertRow(t, db, "regle_mode",
		Field{Name: "groupe_id", Value: gid}, Field{Name: "mandat_id", Value: int64(4)},
		Field{Name: "envoi", Value: "jamais"}, Field{Name: "marque", Value: "marquee"})
	ruleID := insertRow(t, db, "rule",
		Field{Name: "texte", Value: "Answer the test group first."},
		Field{Name: "moments", Value: `["message_received"]`}, Field{Name: "source", Value: "deduit"})
	insertRow(t, db, "rule_target",
		Field{Name: "rule_id", Value: ruleID}, Field{Name: "groupe_id", Value: gid})
	// a retired rule does not count
	retired := insertRow(t, db, "rule",
		Field{Name: "texte", Value: "Retired rule."}, Field{Name: "moments", Value: `["writing"]`},
		Field{Name: "source", Value: "deduit"}, Field{Name: "retiree_le", Value: "2026-01-01T08:00:00Z"})
	insertRow(t, db, "rule_target",
		Field{Name: "rule_id", Value: retired}, Field{Name: "groupe_id", Value: gid})
	// one membership journal line, an addition
	insertRow(t, db, "historique",
		Field{Name: "table_nom", Value: "groupe_membre"}, Field{Name: "ligne_id", Value: memberID},
		Field{Name: "champ", Value: "membre"}, Field{Name: "apres", Value: "1"},
		Field{Name: "par", Value: "code"}, Field{Name: "le", Value: "2026-01-01T08:00:00Z"})
	loc := parisLoc(t)
	before := historiqueRows(t, db)

	list, err := db.GroupList(context.Background(), loc)
	if err != nil || len(list.Groups) != 1 || len(list.Groups[0].Members) != 2 {
		t.Fatalf("list: %+v err=%v", list, err)
	}
	show, err := db.GroupShow(context.Background(), "groupe-test", "2026-06-01T00:00:00Z", loc)
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if show.ID != gid || len(show.Members) != 2 || show.Members[0].Name != "Alex Example" {
		t.Fatalf("members by name: %+v", show.Members)
	}
	if len(show.Mandates) != 2 {
		t.Fatalf("the live mandate and the system row, not the expired one: %+v", show.Mandates)
	}
	if len(show.Rules) != 1 || show.Rules[0] != ruleID {
		t.Fatalf("active rules only: %v", show.Rules)
	}
	if len(show.Trace) != 1 || show.Trace[0].Removed || show.Trace[0].Person == nil || *show.Trace[0].Person != "Alex Example" {
		t.Fatalf("trace: %+v", show.Trace)
	}
	byID, err := db.GroupShow(context.Background(), "7", "2026-06-01T00:00:00Z", loc)
	if err != nil || byID.Slug != "groupe-test" {
		t.Fatalf("by id: %+v err=%v", byID, err)
	}
	if _, err := db.GroupShow(context.Background(), "missing-group", "2026-06-01T00:00:00Z", loc); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("a missing group: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a group read writes nothing")
	}
}
