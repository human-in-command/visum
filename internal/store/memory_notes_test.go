// Unit tests of the topic, note and log reads: the topic listing with its repo, the note
// listing scopes and retired filtering with preview and cutoff, the log filters, and the
// read-only guarantee.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTopicList(t *testing.T) {
	db := openTestDB(t)
	repoID := insertRow(t, db, "depot",
		Field{Name: "nom", Value: "repo-test"}, Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	insertRow(t, db, "sujet",
		Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "beta-test"},
		Field{Name: "libelle", Value: "Beta"}, Field{Name: "perimetre", Value: "assistant"},
		Field{Name: "depot_id", Value: repoID}, Field{Name: "projet_tracker", Value: "PROJ"},
		Field{Name: "mots_cles", Value: "beta words"})
	insertRow(t, db, "sujet",
		Field{Name: "id", Value: int64(2)}, Field{Name: "slug", Value: "first-test"},
		Field{Name: "libelle", Value: "First"}, Field{Name: "perimetre", Value: "titulaire_seul"})
	before := historiqueRows(t, db)

	all, err := db.TopicList(context.Background(), "")
	if err != nil || len(all.Topics) != 2 || all.Topics[0].Slug != "beta-test" || all.Topics[1].Slug != "first-test" {
		t.Fatalf("by slug: %+v err=%v", all, err)
	}
	scoped, err := db.TopicList(context.Background(), "assistant")
	if err != nil || len(scoped.Topics) != 1 || scoped.Topics[0].Repo == nil || *scoped.Topics[0].Repo != "repo-test" {
		t.Fatalf("scoped with its repo: %+v err=%v", scoped, err)
	}
	if scoped.Topics[0].TrackerProject == nil || *scoped.Topics[0].TrackerProject != "PROJ" {
		t.Fatalf("tracker project: %+v", scoped.Topics[0])
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a topic list writes nothing")
	}
}

func TestNoteListScopesCutoffAndPreview(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	long := strings.Repeat("word ", 100)
	insertRow(t, db, "note",
		Field{Name: "id", Value: int64(1)}, Field{Name: "objet_table", Value: "personne"},
		Field{Name: "objet_id", Value: int64(1)}, Field{Name: "texte", Value: long},
		Field{Name: "auteur", Value: "assistant"}, Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	insertRow(t, db, "note",
		Field{Name: "id", Value: int64(2)}, Field{Name: "objet_table", Value: "personne"},
		Field{Name: "objet_id", Value: int64(1)}, Field{Name: "texte", Value: "Retired note."},
		Field{Name: "auteur", Value: "titulaire"}, Field{Name: "valide_du", Value: "2026-01-02T08:00:00Z"},
		Field{Name: "valide_au", Value: "2026-02-01T08:00:00Z"})
	insertRow(t, db, "note",
		Field{Name: "id", Value: int64(3)}, Field{Name: "objet_table", Value: "dossier"},
		Field{Name: "objet_id", Value: int64(9)}, Field{Name: "texte", Value: "Case note."},
		Field{Name: "auteur", Value: "assistant"}, Field{Name: "valide_du", Value: "2026-01-03T08:00:00Z"})
	loc := parisLoc(t)
	before := historiqueRows(t, db)

	active, err := db.NoteList(context.Background(), NoteListOptions{Location: loc})
	if err != nil || len(active.Notes) != 2 || active.Total != 2 {
		t.Fatalf("active notes by default: %+v err=%v", active, err)
	}
	if active.Notes[0].ID != 3 { // newest id first
		t.Fatalf("order: %+v", active.Notes)
	}
	onPerson, err := db.NoteList(context.Background(), NoteListOptions{On: "person:1", Location: loc})
	if err != nil || len(onPerson.Notes) != 1 || onPerson.Notes[0].Object != "person" {
		t.Fatalf("scoped, public table word: %+v err=%v", onPerson, err)
	}
	if !strings.HasSuffix(onPerson.Notes[0].Text, "…") || len([]rune(onPerson.Notes[0].Text)) != 300 {
		t.Fatalf("the long text previews at 300: %q", onPerson.Notes[0].Text)
	}
	withRetired, err := db.NoteList(context.Background(), NoteListOptions{All: true, Location: loc})
	if err != nil || len(withRetired.Notes) != 3 {
		t.Fatalf("retired included on demand: %+v err=%v", withRetired, err)
	}
	one := 1
	warned := ""
	cut, err := db.NoteList(context.Background(), NoteListOptions{All: true, Limit: &one, Warn: func(msg string) { warned = msg }})
	if err != nil || len(cut.Notes) != 1 || cut.Total != 3 || !cut.Truncated || warned == "" {
		t.Fatalf("cut notes: %+v warned=%q err=%v", cut, warned, err)
	}
	if _, err := db.NoteList(context.Background(), NoteListOptions{On: "unknown:1"}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("a bad scope: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a note list writes nothing")
	}
}

func TestLogListFilters(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedCase(t, db, 5, "First case", "ouvert", "")
	insertRow(t, db, "journal",
		Field{Name: "id", Value: int64(1)}, Field{Name: "le", Value: "2026-10-01T09:00:00Z"},
		Field{Name: "type", Value: "interaction"}, Field{Name: "titre", Value: "Call notes"},
		Field{Name: "texte", Value: "Spoke at length."}, Field{Name: "personne_id", Value: int64(1)})
	insertRow(t, db, "journal",
		Field{Name: "id", Value: int64(2)}, Field{Name: "le", Value: "2026-10-02T09:00:00Z"},
		Field{Name: "type", Value: "operation"}, Field{Name: "titre", Value: "Case step"},
		Field{Name: "dossier_id", Value: int64(5)}, Field{Name: "ticket", Value: "PROJ-9"})
	insertRow(t, db, "journal",
		Field{Name: "id", Value: int64(3)}, Field{Name: "le", Value: "2026-10-03T09:00:00Z"},
		Field{Name: "type", Value: "audit"}, Field{Name: "titre", Value: "Audit line"})
	loc := parisLoc(t)
	before := historiqueRows(t, db)

	all, _, err := db.LogList(context.Background(), LogListOptions{Location: loc})
	if err != nil || len(all.Entries) != 3 || all.Entries[0].ID != 3 {
		t.Fatalf("newest first: %+v err=%v", all, err)
	}
	byPerson, _, err := db.LogList(context.Background(), LogListOptions{PersonRef: "acc-1", Location: loc})
	if err != nil || len(byPerson.Entries) != 1 || byPerson.Entries[0].Title != "Call notes" {
		t.Fatalf("by person: %+v err=%v", byPerson, err)
	}
	caseID := int64(5)
	byCase, _, err := db.LogList(context.Background(), LogListOptions{CaseID: &caseID})
	if err != nil || len(byCase.Entries) != 1 || byCase.Entries[0].Ticket == nil || *byCase.Entries[0].Ticket != "PROJ-9" {
		t.Fatalf("by case: %+v err=%v", byCase, err)
	}
	byType, _, err := db.LogList(context.Background(), LogListOptions{Type: "audit"})
	if err != nil || len(byType.Entries) != 1 {
		t.Fatalf("by type: %+v err=%v", byType, err)
	}
	if _, _, err := db.LogList(context.Background(), LogListOptions{PersonRef: "Nobody Hereton"}); !errors.Is(err, ErrPersonNotFound) {
		t.Fatalf("an unknown person filter: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a log list writes nothing")
	}
}
