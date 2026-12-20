// Tests of the native `wakeup list` and `wakeup close` commands on a seeded temporary database,
// and of the delegation of `wakeup show` and leaf help to Python.
package main

import (
	"context"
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
	if item["messages"] != float64(1) || item["cause"] != "incoming_message" {
		t.Errorf("item: %+v", item)
	}
}

func TestWakeupShowAndCloseDelegate(t *testing.T) {
	_, dbPath := settingEnv(t)
	seedWakeupCmd(t, dbPath)
	for _, argv := range [][]string{
		{"wakeup", "show", "1"},
		{"--json", "wakeup", "show", "999"},
		{"wakeup", "list", "--help"},
		{"wakeup", "close", "--help"},
	} {
		if _, _, code := call(t, argv...); code != 42 {
			t.Fatalf("%v must delegate to Python, exit %d", argv, code)
		}
	}
	stdout, stderr, code := call(t, "--json", "wakeup", "close", "1", "--follow-up", "nothing", "--messages", "ignored", "--dry-run")
	if code != 0 {
		t.Fatalf("close dry-run: exit %d stdout %s stderr %q", code, stdout, stderr)
	}
	doc := decodeEnvelope(t, stdout)
	if doc["command"] != "wakeup close" {
		t.Fatalf("command: %v", doc["command"])
	}
	data := dataOf(t, doc)
	if data["wakeup"] != float64(1) || data["follow_up"] != "nothing" || data["dry_run"] != true || data["qualified_messages"] != float64(1) {
		t.Errorf("close dry-run data: %+v", data)
	}
}
