// Tests of the native `wakeup list` and `wakeup show` commands on a seeded temporary database:
// the listing, the read-only showing (a second show still reads as a first call, nothing is
// acknowledged in the database), the not-found and usage refusals, and close delegation.
package main

import (
	"context"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// seedWakeupCmd writes one canal, two messages, one wake-up and an image attachment.
func seedWakeupCmd(t *testing.T, dbPath string) {
	t.Helper()
	db, err := store.OpenDepot(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	err = db.Tx(context.Background(), func(ops core.StoreOps) error {
		ctx := context.Background()
		steps := []struct {
			query string
			args  []any
		}{
			{"INSERT INTO canal (systeme, type, ref_externe, titre) VALUES (?,?,?,?)",
				[]any{"m365", "chat_1a1", "chat-fixture", "Fixture chat"}},
			{"INSERT INTO message (canal_id, auteur_nom, recu_le, objet, corps_texte, a_pieces, statut) VALUES (?,?,?,?,?,?,?)",
				[]any{1, "Nadia Essai", "2026-10-20T07:00:00Z", "Renewal", "Earlier line of the thread.", 0, "nouveau"}},
			{"INSERT INTO message (canal_id, auteur_nom, recu_le, objet, corps_texte, a_pieces, statut) VALUES (?,?,?,?,?,?,?)",
				[]any{1, "Nadia Essai", "2026-10-20T08:00:00Z", "Renewal", "Please renew the contract.", 1, "nouveau"}},
			{"INSERT INTO reveil (le, agent, motif, detail) VALUES (?,?,?,?)",
				[]any{"2026-10-20T08:01:00Z", "fixture-agent", "message_entrant", "1 new message"}},
			{"INSERT INTO reveil_message (reveil_id, message_id) VALUES (?,?)", []any{1, 2}},
			{"INSERT INTO piece (message_id, nom, genre) VALUES (?,?,?)", []any{2, "scan.pdf", "image"}},
		}
		for _, step := range steps {
			if _, err := ops.Exec(ctx, step.query, step.args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestWakeupListNative(t *testing.T) {
	_, dbPath := settingEnv(t)
	seedWakeupCmd(t, dbPath)
	stdout, stderr, code := call(t, "--json", "wakeup", "list")
	if code != 0 {
		t.Fatalf("list: exit %d stdout %s stderr %q", code, stdout, stderr)
	}
	doc := decodeEnvelope(t, stdout)
	if doc["command"] != "wakeup list" {
		t.Fatalf("command: %v", doc["command"])
	}
	data := dataOf(t, doc)
	wakeups, _ := data["wakeups"].([]any)
	if len(wakeups) != 1 || data["total"] != float64(1) || data["truncated"] != false {
		t.Fatalf("list data: %+v", data)
	}
	item, _ := wakeups[0].(map[string]any)
	if item["messages"] != float64(1) || item["cause"] != "message_entrant" {
		t.Errorf("item: %+v", item)
	}
}

func TestWakeupShowIsReadOnly(t *testing.T) {
	_, dbPath := settingEnv(t)
	seedWakeupCmd(t, dbPath)
	for attempt := 0; attempt < 2; attempt++ {
		stdout, _, code := call(t, "--json", "wakeup", "show", "1")
		if code != 0 {
			t.Fatalf("show: exit %d stdout %s", code, stdout)
		}
		doc := decodeEnvelope(t, stdout)
		if doc["command"] != "wakeup show" {
			t.Fatalf("command: %v", doc["command"])
		}
		data := dataOf(t, doc)
		if data["first_call"] != true {
			t.Fatalf("a read-only show never acknowledges, attempt %d: %+v", attempt, data["first_call"])
		}
		messages, _ := data["messages"].([]any)
		if len(messages) != 1 {
			t.Fatalf("one message: %v", data["messages"])
		}
		msg, _ := messages[0].(map[string]any)
		if msg["body_text"] != "Please renew the contract." {
			t.Errorf("body: %v", msg["body_text"])
		}
		if images, _ := msg["images"].(string); !strings.Contains(images, "attachment read") {
			t.Errorf("images line: %v", msg["images"])
		}
		before, _ := msg["before"].([]any)
		if len(before) != 1 {
			t.Errorf("one previous message: %v", msg["before"])
		}
	}
}

func TestWakeupShowRefusalsAndCloseDelegation(t *testing.T) {
	_, dbPath := settingEnv(t)
	seedWakeupCmd(t, dbPath)
	stdout, _, code := call(t, "--json", "wakeup", "show", "999")
	if code != 5 {
		t.Fatalf("unknown wake-up: exit %d stdout %s", code, stdout)
	}
	doc := decodeEnvelope(t, stdout)
	if codeName, reason := errorReason(t, doc); codeName != "not_found" || !strings.Contains(reason, "wake-up #999") {
		t.Fatalf("not found: %s %q", codeName, reason)
	}
	stdout, _, code = call(t, "--json", "wakeup", "show", "abc")
	if code != 2 {
		t.Fatalf("non-numeric id: exit %d stdout %s", code, stdout)
	}
	_, _, code = call(t, "wakeup", "close", "1", "--suite", "agi")
	if code != 42 {
		t.Fatalf("close must delegate to Python, exit %d", code)
	}
	_, _, code = call(t, "wakeup", "list", "--help")
	if code != 42 {
		t.Fatalf("leaf help must delegate to Python, exit %d", code)
	}
}
