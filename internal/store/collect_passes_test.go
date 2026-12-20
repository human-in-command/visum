package store

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestEncodeCursorsJSONPreservesUnicodeAndNonEscapedChars(t *testing.T) {
	raw, err := encodeCursorsJSON(core.ConnectorCursors{
		"notes": json.RawMessage(`{"48:notes":["2026-10-16T09:00:00Z","a&b"]}`),
		"v":     json.RawMessage(`1`),
	})
	if err != nil {
		t.Fatalf("encodeCursorsJSON: %v", err)
	}
	if raw == "" || raw[len(raw)-1] == '\n' {
		t.Fatalf("expected trimmed JSON string, got %q", raw)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("round-trip decode failed: %v", err)
	}
	if string(decoded["notes"]) != `{"48:notes":["2026-10-16T09:00:00Z","a&b"]}` {
		t.Errorf("notes cursor altered or HTML-escaped: %s", decoded["notes"])
	}
}

func TestMergeSortedOwnerAddresses(t *testing.T) {
	got := mergeSortedOwnerAddresses("bob@example.com,alice@example.com",
		[]string{"ALICE@example.com", " Carol@Example.com ", ""})
	want := "alice@example.com,bob@example.com,carol@example.com"
	if got != want {
		t.Errorf("mergeSortedOwnerAddresses: got %q, want %q", got, want)
	}
}

func TestAnsweredIDsFromDiscussionRows(t *testing.T) {
	rows := []map[string]any{
		{
			"id": int64(1), "canal_id": int64(10), "canal_type": core.ChannelTypeChat1a1,
			"recu_le": "2026-10-16T09:00:00Z", "emetteur": core.SenderOther,
			"de_titulaire": int64(0), "statut": "nouveau", "auteur_personne_id": int64(7),
		},
		{
			"id": int64(2), "canal_id": int64(10), "canal_type": core.ChannelTypeChat1a1,
			"recu_le": "2026-10-16T09:05:00Z", "emetteur": core.SenderOwner,
			"de_titulaire": int64(1), "statut": "clos", "auteur_personne_id": int64(1),
		},
		{
			"id": int64(3), "canal_id": int64(10), "canal_type": core.ChannelTypeChat1a1,
			"recu_le": "2026-10-16T09:10:00Z", "emetteur": core.SenderOther,
			"de_titulaire": int64(0), "statut": "nouveau", "auteur_personne_id": int64(7),
		},
	}
	got := answeredIDsFromDiscussionRows(rows, []int64{1, 3})
	want := map[int64]bool{1: true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("answeredIDsFromDiscussionRows: got %+v, want %+v", got, want)
	}
}

func TestNewCollectionLockInMemoryIsNoOp(t *testing.T) {
	db := &DB{path: ""}
	lock := db.NewCollectionLock("collecte") //nolint:misspell // lock name shared with Python
	if !lock.Acquire() {
		t.Fatal("in-memory DB collection lock must always acquire without touching disk")
	}
	lock.Release()
}
