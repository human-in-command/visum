// Tests of the native `wakeup list` command on a seeded temporary database, and of the native
// leaf help (`wakeup show`, `wakeup close`, `wakeup incoming` and the pace verbs).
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
	if item["messages"] != float64(1) || item["cause"] != "incoming_message" {
		t.Errorf("item: %+v", item)
	}
}

func TestWakeupLeafHelpIsNative(t *testing.T) {
	_, dbPath := settingEnv(t)
	seedWakeupCmd(t, dbPath)
	for _, argv := range [][]string{
		{"wakeup", "show", "--help"},
		{"wakeup", "list", "--help"},
		{"wakeup", "close", "--help"},
		{"wakeup", "incoming", "--help"},
		{"wakeup", "pace", "--help"},
		{"wakeup", "pace", "list", "--help"},
		{"wakeup", "pace", "set", "--help"},
		{"wakeup", "pace", "stop", "--help"},
	} {
		stdout, stderr, code := call(t, argv...)
		if code != 0 {
			t.Fatalf("%v: exit %d stderr %q", argv, code, stderr)
		}
		if len(delegatedArgv) != 0 {
			t.Fatalf("%v must render natively, got %v", argv, delegatedArgv)
		}
		if !strings.Contains(stdout, "usage: visum "+strings.Join(argv[:len(argv)-1], " ")) || !strings.Contains(stdout, "-h, --help") {
			t.Fatalf("%v: unexpected help: %s", argv, stdout)
		}
	}
}
