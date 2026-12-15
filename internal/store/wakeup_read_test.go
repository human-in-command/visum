// Unit tests of the read-only wake-up queries: listing newest first with message counts and the
// true total, showing one wake-up with its messages, images and previous messages, and reading
// nothing at all when the wake-up does not exist.
package store

import (
	"context"
	"database/sql"
	"testing"
)

func seedWakeupFixture(t *testing.T, db *DB) (int64, int64) {
	t.Helper()
	execState(t, db,
		"INSERT INTO canal (systeme, type, ref_externe, titre) VALUES (?,?,?,?)",
		"m365", "chat_1a1", "chat-fixture", "Fixture chat")
	var canalID int64
	err := db.readConn(context.Background(), func(c *sql.Conn) error {
		return c.QueryRowContext(context.Background(), "SELECT id FROM canal WHERE ref_externe='chat-fixture'").Scan(&canalID)
	})
	if err != nil {
		t.Fatal(err)
	}
	insertMessage := func(received, body string, pieces int64) int64 {
		execState(t, db,
			"INSERT INTO message (canal_id, auteur_nom, recu_le, objet, corps_texte, a_pieces, statut) VALUES (?,?,?,?,?,?,?)",
			canalID, "Nadia Essai", received, "Renewal", body, pieces, "nouveau") //nolint:misspell // stored status value, shared with Python
		var id int64
		err := db.readConn(context.Background(), func(c *sql.Conn) error {
			return c.QueryRowContext(context.Background(), "SELECT MAX(id) FROM message").Scan(&id)
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	earlier := insertMessage("2026-10-20T07:00:00Z", "Earlier line of the thread.", 0)
	request := insertMessage("2026-10-20T08:00:00Z", "Please renew the contract.", 1)
	execState(t, db, "INSERT INTO reveil (le, agent, motif, detail) VALUES (?,?,?,?)",
		"2026-10-20T08:01:00Z", "fixture-agent", "message_entrant", "1 new message") //nolint:misspell // stored wake-up reason, shared with Python
	execState(t, db, "INSERT INTO reveil_message (reveil_id, message_id) VALUES (?,?)", 1, request)
	execState(t, db, "INSERT INTO piece (message_id, nom, genre) VALUES (?,?,?)", request, "scan.pdf", "image")
	execState(t, db, "INSERT INTO reveil (le, agent, motif, suite) VALUES (?,?,?,?)",
		"2026-10-20T07:30:00Z", "fixture-agent", "point", "agi") //nolint:misspell // stored wake-up reason, shared with Python
	execState(t, db, "INSERT INTO reveil_message (reveil_id, message_id) VALUES (?,?)", 2, earlier)
	return canalID, request
}

func TestWakeupListOpenOnlyAndTotal(t *testing.T) {
	db := openTestDB(t)
	seedWakeupFixture(t, db)
	items, total, err := db.WakeupList(context.Background(), false, 30)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 || items[0].Messages != 1 {
		t.Fatalf("open list: total=%d items=%+v", total, items)
	}
	items, total, err = db.WakeupList(context.Background(), true, 1)
	if err != nil || total != 2 || len(items) != 1 || items[0].Wakeup.ID != 2 {
		t.Fatalf("all list capped: total=%d items=%+v err=%v", total, items, err)
	}
}

func TestWakeupShowReadsMessagesWithoutWriting(t *testing.T) {
	db := openTestDB(t)
	_, request := seedWakeupFixture(t, db)
	data, found, err := db.WakeupShow(context.Background(), 1)
	if err != nil || !found {
		t.Fatalf("show: found=%v err=%v", found, err)
	}
	if len(data.Messages) != 1 {
		t.Fatalf("messages: %+v", data.Messages)
	}
	msg := data.Messages[0]
	if msg.ID != request || len(msg.Images) != 1 || msg.AttachNotListed {
		t.Fatalf("message row: %+v", msg)
	}
	if len(msg.Previous) != 1 || len(msg.Precedents) == 0 {
		t.Fatalf("previous/precedents: prev=%d prec=%d", len(msg.Previous), len(msg.Precedents))
	}
	// The read recorded nothing: the wake-up is still unacknowledged afterwards.
	if data.Wakeup.AcknowledgedAt != nil {
		t.Fatalf("show must not acknowledge: %v", *data.Wakeup.AcknowledgedAt)
	}
	again, _, err := db.WakeupList(context.Background(), false, 30)
	if err != nil || len(again) != 1 {
		t.Fatalf("after show %v %v", again, err)
	}
	if _, found, err := db.WakeupShow(context.Background(), 999); err != nil || found {
		t.Fatalf("unknown wake-up: found=%v err=%v", found, err)
	}
}
