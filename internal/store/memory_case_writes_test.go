// Unit tests of the case writes: the opening with its journal, people and burst, the status change
// with its closure cascade and its dry run, the idempotent link and the unlink that keeps a trace.
// In-memory databases only, closed at the end of each test.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"strconv"
	"testing"
)

// seedCaseCanal writes the channel and the three messages of the burst tests: the one the case
// opens from, an open message of someone else, and the owner's reply.
func seedCaseCanal(t *testing.T, db *DB) {
	t.Helper()
	insertRow(t, db, "espace", Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "work-fixture"},
		Field{Name: "nom", Value: "Work Fixture"}, Field{Name: "categorie", Value: "pro"})
	insertRow(t, db, "canal", Field{Name: "id", Value: int64(20)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:20"},
		Field{Name: "titre", Value: "Kim chat"}, Field{Name: "espace_id", Value: int64(1)})
	insertRow(t, db, "message", Field{Name: "id", Value: int64(100)}, Field{Name: "canal_id", Value: int64(20)},
		Field{Name: "recu_le", Value: "2026-12-10T15:00:00Z"}, Field{Name: "statut", Value: "a_repondre"},
		Field{Name: "emetteur", Value: "autrui"}, Field{Name: "de_titulaire", Value: int64(0)})
	insertRow(t, db, "message", Field{Name: "id", Value: int64(101)}, Field{Name: "canal_id", Value: int64(20)},
		Field{Name: "recu_le", Value: "2026-12-10T16:00:00Z"}, Field{Name: "statut", Value: "nouveau"},
		Field{Name: "emetteur", Value: "autrui"}, Field{Name: "de_titulaire", Value: int64(0)})
	insertRow(t, db, "message", Field{Name: "id", Value: int64(102)}, Field{Name: "canal_id", Value: int64(20)},
		Field{Name: "recu_le", Value: "2026-12-10T17:00:00Z"}, Field{Name: "statut", Value: "a_repondre"},
		Field{Name: "emetteur", Value: "titulaire"}, Field{Name: "de_titulaire", Value: int64(1)})
}

func TestCaseOpenWritesTheCaseItsJournalAndItsPeople(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"})

	result, err := db.CaseOpen(ctx, CaseOpenInput{
		Title: "Renewal", TopicID: 1, PeopleIDs: []int64{1}, State: "attente_tiers",
		Deadline: "2026-12-31T08:00:00Z", NeverRetry: true, By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || result.ID == 0 || result.Title != "Renewal" || result.State != "attente_tiers" {
		t.Fatalf("open: %+v %v", result, err)
	}
	row := storeOne(t, db, "SELECT * FROM dossier WHERE id=?", result.ID)
	if row == nil || row["titre"] != "Renewal" || row["etat"] != "attente_tiers" ||
		row["echeance"] != "2026-12-31T08:00:00Z" || row["ne_jamais_relancer"] != int64(1) ||
		row["sujet_id"] != int64(1) || row["ouvert_le"] != "2026-12-17T10:00:00Z" {
		t.Fatalf("the case carries its columns: %+v", row)
	}
	// The opening state line, the six journaled columns and the person.
	etat := storeOne(t, db, "SELECT * FROM dossier_etat WHERE dossier_id=?", result.ID)
	if etat == nil || etat["etat"] != "attente_tiers" || etat["raison"] != "ouverture" {
		t.Errorf("the opening is journaled: %+v", etat)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='dossier' AND ligne_id=?", result.ID); n != 6 {
		t.Errorf("every column is journaled: %d", n)
	}
	member := storeOne(t, db, "SELECT * FROM dossier_personne WHERE dossier_id=? AND personne_id=1", result.ID)
	if member == nil {
		t.Error("the person joined the case")
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='dossier_personne'"); n != 0 {
		t.Errorf("the person line is not journaled: %d", n)
	}
}

func TestCaseOpenBurstAttachesTheOpenMessages(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedCaseCanal(t, db)

	result, err := db.CaseOpen(ctx, CaseOpenInput{
		Title: "From message", State: "ouvert", FromID: 100, By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || !result.From {
		t.Fatalf("open from a message: %+v %v", result, err)
	}
	// The message itself, the other open one of the conversation; the owner's reply stays out.
	if len(result.Attached) != 2 || result.Attached[0] != 100 || result.Attached[1] != 101 {
		t.Fatalf("the burst: %v", result.Attached)
	}
	for _, id := range []int64{100, 101} {
		row := storeOne(t, db, "SELECT dossier_id FROM message WHERE id=?", id)
		if row == nil || row["dossier_id"] != result.ID {
			t.Errorf("message %d joined the case: %+v", id, row)
		}
	}
	reply := storeOne(t, db, "SELECT dossier_id FROM message WHERE id=102")
	if reply["dossier_id"] != nil {
		t.Errorf("the reply stays out: %+v", reply)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='message' AND champ='dossier_id'"); n != 2 {
		t.Errorf("the attachment is journaled: %d", n)
	}
}

func TestCaseOpenRefusesABurstFromAMissingMessage(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := db.CaseOpen(ctx, CaseOpenInput{Title: "T", FromID: 99, By: "assistant"}); !errors.Is(err, ErrMessageNotFound) {
		t.Errorf("a missing message: %v", err)
	}
}

func TestCaseStateClosesAndCascades(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "espace", Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "work-fixture"},
		Field{Name: "nom", Value: "Work Fixture"}, Field{Name: "categorie", Value: "pro"})
	insertRow(t, db, "canal", Field{Name: "id", Value: int64(20)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:20"},
		Field{Name: "titre", Value: "Kim chat"}, Field{Name: "espace_id", Value: int64(1)})
	caseID, err := db.CaseOpen(ctx, CaseOpenInput{Title: "T", State: "ouvert", By: "assistant", Now: "2026-12-10T09:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	for _, seed := range []struct {
		id     int64
		when   string
		statut string
	}{
		{100, "2026-12-10T15:00:00Z", "a_repondre"},
		{101, "2026-12-10T16:00:00Z", "nouveau"},
		{102, "2026-12-10T17:00:00Z", "clos"},
	} {
		insertRow(t, db, "message", Field{Name: "id", Value: seed.id}, Field{Name: "canal_id", Value: int64(20)},
			Field{Name: "recu_le", Value: seed.when}, Field{Name: "statut", Value: seed.statut},
			Field{Name: "dossier_id", Value: caseID.ID})
	}

	result, err := db.CaseState(ctx, CaseStateInput{
		CaseID: caseID.ID, State: "clos", Reason: strPtr("done"), By: "titulaire", Now: "2026-12-17T10:00:00Z"})
	if err != nil || !result.Closing || result.Before != "ouvert" || result.State != "clos" {
		t.Fatalf("close: %+v %v", result, err)
	}
	if result.Reason != "case_closed #"+strconv.FormatInt(result.ID, 10) {
		t.Errorf("the coded reason: %q", result.Reason)
	}
	// The two open messages close, oldest first; the closed one stands.
	if len(result.Closed) != 2 || result.Closed[0] != 100 || result.Closed[1] != 101 {
		t.Fatalf("the cascade: %v", result.Closed)
	}
	row := storeOne(t, db, "SELECT etat, clos_le FROM dossier WHERE id=?", caseID.ID)
	if row["etat"] != "clos" || row["clos_le"] != "2026-12-17T10:00:00Z" {
		t.Errorf("the case closed: %+v", row)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM message_statut WHERE message_id IN (100,101) AND statut='clos'"); n != 2 {
		t.Errorf("the messages closed: %d", n)
	}
	journal := storeOne(t, db, "SELECT raison FROM message_statut WHERE message_id=100")
	if journal["raison"] != result.Reason {
		t.Errorf("the closure reason: %+v", journal)
	}
	states := storeMany(t, db, "SELECT etat, raison FROM dossier_etat WHERE dossier_id=? ORDER BY id", caseID.ID)
	if len(states) != 2 || states[1]["raison"] != "done" {
		t.Errorf("the status journal: %+v", states)
	}
}

func TestCaseStateDryRunWritesNothing(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	caseID, err := db.CaseOpen(ctx, CaseOpenInput{Title: "T", State: "ouvert", By: "assistant", Now: "2026-12-10T09:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := db.CaseState(ctx, CaseStateInput{
		CaseID: caseID.ID, State: "attente_titulaire", Deadline: "2026-12-31T08:00:00Z",
		DryRun: true, By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || result.Before != "ouvert" || result.State != "attente_titulaire" ||
		result.Deadline != "2026-12-31T08:00:00Z" {
		t.Fatalf("the plan: %+v %v", result, err)
	}
	row := storeOne(t, db, "SELECT etat, clos_le FROM dossier WHERE id=?", caseID.ID)
	if row["etat"] != "ouvert" || row["clos_le"] != nil {
		t.Errorf("nothing was written: %+v", row)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM dossier_etat WHERE dossier_id=?", caseID.ID); n != 1 {
		t.Errorf("only the opening line stands: %d", n)
	}
}

func TestCaseStateWithoutChangeTouchesNoState(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	caseID, err := db.CaseOpen(ctx, CaseOpenInput{Title: "T", State: "ouvert", By: "assistant", Now: "2026-12-10T09:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := db.CaseState(ctx, CaseStateInput{
		CaseID: caseID.ID, State: "ouvert", By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || result.Before != "ouvert" || result.State != "ouvert" || result.Closing {
		t.Fatalf("the same state: %+v %v", result, err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM dossier_etat WHERE dossier_id=?", caseID.ID); n != 1 {
		t.Errorf("no new state line: %d", n)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='dossier' AND ligne_id=?", caseID.ID); n != 6 {
		t.Errorf("no new journal line: %d", n)
	}
}

func TestCaseLinkIsIdempotentOnTheExactLink(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	caseID, err := db.CaseOpen(ctx, CaseOpenInput{Title: "T", State: "ouvert", By: "assistant", Now: "2026-12-10T09:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := db.CaseLink(ctx, caseID.ID, "tracker", "ticket", "fx-1", strPtr("Issue one"))
	if err != nil || first == 0 {
		t.Fatalf("link: %d %v", first, err)
	}
	again, err := db.CaseLink(ctx, caseID.ID, "tracker", "ticket", "fx-1", nil)
	if err != nil || again != first {
		t.Fatalf("the same link answers its id: %d %v", again, err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM lien"); n != 1 {
		t.Errorf("one link only: %d", n)
	}
	other, err := db.CaseLink(ctx, caseID.ID, "tracker", "ticket", "fx-2", nil)
	if err != nil || other == first {
		t.Errorf("another value is another link: %d %v", other, err)
	}
}

func TestCaseUnlinkCheckRefusesWhatItIsNot(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := db.CaseUnlinkCheck(ctx, 99); !errors.Is(err, ErrLinkNotFound) {
		t.Errorf("a missing link: %v", err)
	}
	seedPerson(t, db, 1, "camille-dupont", "Camille Dupont")
	linkID := insertRow(t, db, "lien", Field{Name: "objet_table", Value: "personne"},
		Field{Name: "objet_id", Value: int64(1)}, Field{Name: "systeme", Value: "bridge"},
		Field{Name: "type", Value: "fil"}, Field{Name: "valeur", Value: "x"})
	info, err := db.CaseUnlinkCheck(ctx, linkID)
	if !errors.Is(err, ErrLinkNotCase) || info.ObjectTable != "personne" {
		t.Errorf("a link of another object: %+v %v", info, err)
	}
}

func TestCaseUnlinkRemovesAndJournals(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	caseID, err := db.CaseOpen(ctx, CaseOpenInput{Title: "T", State: "ouvert", By: "assistant", Now: "2026-12-10T09:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	linkID, err := db.CaseLink(ctx, caseID.ID, "tracker", "ticket", "fx-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	info, err := db.CaseUnlinkCheck(ctx, linkID)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CaseUnlink(ctx, info, 0, "titulaire"); err != nil {
		t.Fatal(err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM lien"); n != 0 {
		t.Errorf("the link is gone: %d", n)
	}
	journal := storeOne(t, db, "SELECT * FROM historique WHERE table_nom='lien' AND ligne_id=? AND champ='lien'", linkID)
	if journal == nil || journal["avant"] != "tracker:ticket:fx-1" || journal["apres"] != nil {
		t.Errorf("the removal is traced: %+v", journal)
	}
}
