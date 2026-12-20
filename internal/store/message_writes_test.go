// Unit tests of the native message writes of #453: `message confirm` over the shared triage list,
// the sender correction and its journal, the reading-seen plan and its closures. In-memory
// databases only, closed at the end of each test.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"testing"
)

// seedConfirmCanal writes one conversation holding a `to_confirm` pair: an open question of someone
// else, then the owner's reply that covers it, and an earlier closed message of the owner.
func seedConfirmCanal(t *testing.T, db *DB) {
	t.Helper()
	insertRow(t, db, "espace", Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "work-fixture"},
		Field{Name: "nom", Value: "Work Fixture"}, Field{Name: "categorie", Value: "pro"})
	insertRow(t, db, "canal", Field{Name: "id", Value: int64(30)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:30"},
		Field{Name: "titre", Value: "Fixture chat"}, Field{Name: "espace_id", Value: int64(1)})
	insertRow(t, db, "message", Field{Name: "id", Value: int64(200)}, Field{Name: "canal_id", Value: int64(30)},
		Field{Name: "recu_le", Value: "2026-12-18T09:00:00Z"}, Field{Name: "statut", Value: "a_lire"},
		Field{Name: "emetteur", Value: "autrui"}, Field{Name: "de_titulaire", Value: int64(0)})
	insertRow(t, db, "message", Field{Name: "id", Value: int64(201)}, Field{Name: "canal_id", Value: int64(30)},
		Field{Name: "recu_le", Value: "2026-12-18T10:00:00Z"}, Field{Name: "statut", Value: "clos"},
		Field{Name: "emetteur", Value: "titulaire"}, Field{Name: "de_titulaire", Value: int64(1)})
}

func TestMessageConfirmSettledClosesEveryToConfirmMessage(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedConfirmCanal(t, db)

	result, err := db.MessageConfirm(ctx, 30, true, "assistant", "2026-12-18T11:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if result.Conversation != 30 || result.Status != "clos" || len(result.IDs) != 1 || result.IDs[0] != 200 {
		t.Fatalf("result: %+v", result)
	}
	if len(result.CoveredBy) != 1 || result.CoveredBy[0] != 201 {
		t.Fatalf("covered by: %v", result.CoveredBy)
	}
	row := storeOne(t, db, "SELECT * FROM message_statut WHERE message_id=200")
	if row == nil || row["statut"] != "clos" || row["raison"] != "settled_by_reply #201" {
		t.Fatalf("the closure is journaled with its coded reason: %+v", row)
	}
	if row := storeOne(t, db, "SELECT statut FROM message WHERE id=200"); row == nil || row["statut"] != "clos" {
		t.Fatalf("the cache column is refreshed: %+v", row)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM message_statut"); n != 1 {
		t.Fatalf("only the to_confirm message is written: %d", n)
	}
}

func TestMessageConfirmToReplyLeavesNoReason(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedConfirmCanal(t, db)

	result, err := db.MessageConfirm(ctx, 30, false, "assistant", "2026-12-18T11:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "a_repondre" || len(result.IDs) != 1 {
		t.Fatalf("result: %+v", result)
	}
	row := storeOne(t, db, "SELECT * FROM message_statut WHERE message_id=200")
	if row == nil || row["statut"] != "a_repondre" || row["raison"] != nil {
		t.Fatalf("to_reply carries no reason: %+v", row)
	}
}

func TestMessageConfirmOfAnUnknownConversationWritesNothing(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedConfirmCanal(t, db)

	result, err := db.MessageConfirm(ctx, 99, true, "assistant", "2026-12-18T11:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.IDs) != 0 || len(result.CoveredBy) != 0 {
		t.Fatalf("result: %+v", result)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM message_statut"); n != 0 {
		t.Fatalf("nothing is written: %d", n)
	}
}

func TestMessageSenderJournalsTheCorrectionWithItsApproval(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedConfirmCanal(t, db)

	row, err := db.MessageSender(ctx, 201)
	if err != nil || row.Sender == nil || *row.Sender != "titulaire" {
		t.Fatalf("read: %+v %v", row, err)
	}
	changed, err := db.MessageSenderSet(ctx, 201, "autrui", "assistant", 7, row)
	if err != nil || !changed {
		t.Fatalf("set: %v %v", changed, err)
	}
	line := storeOne(t, db, "SELECT * FROM historique WHERE table_nom='message' AND ligne_id=201")
	if line == nil || line["champ"] != "emetteur" || line["avant"] != "titulaire" ||
		line["apres"] != "autrui" || line["parole_id"] != int64(7) {
		t.Fatalf("the correction is journaled with its approval: %+v", line)
	}
	if row := storeOne(t, db, "SELECT emetteur FROM message WHERE id=201"); row == nil || row["emetteur"] != "autrui" {
		t.Fatalf("the value is posed: %+v", row)
	}
}

func TestMessageSenderOfAnAlreadyPosedValueWritesNothing(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedConfirmCanal(t, db)

	row, err := db.MessageSender(ctx, 200)
	if err != nil || row.Sender == nil || *row.Sender != "autrui" {
		t.Fatalf("read: %+v %v", row, err)
	}
	changed, err := db.MessageSenderSet(ctx, 200, "autrui", "assistant", 0, row)
	if err != nil || changed {
		t.Fatalf("set: %v %v", changed, err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='message'"); n != 0 {
		t.Fatalf("nothing is journaled: %d", n)
	}
}

func TestMessageSenderOfAnAbsentMessage(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := db.MessageSender(ctx, 999); err == nil {
		t.Fatal("an absent message is refused")
	}
}
