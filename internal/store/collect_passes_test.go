package store

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
	lock, err := db.NewCollectionLock(context.Background(), "collecte") //nolint:misspell // lock name shared with Python
	if err != nil {
		t.Fatalf("NewCollectionLock: %v", err)
	}
	if held, err := lock.Acquire(); err != nil || !held {
		t.Fatal("in-memory DB collection lock must always acquire without touching disk")
	}
	lock.Release()
}

func TestResolveLockDBPathResolvesSymlink(t *testing.T) {
	dir := t.TempDir()
	realFile := filepath.Join(dir, "real.db")
	if err := os.WriteFile(realFile, nil, 0o600); err != nil {
		t.Fatalf("create dummy file: %v", err)
	}
	linkFile := filepath.Join(dir, "link.db")
	if err := os.Symlink(realFile, linkFile); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	want, err := filepath.EvalSymlinks(realFile)
	if err != nil {
		t.Fatalf("EvalSymlinks(realFile): %v", err)
	}
	if got := resolveLockDBPath(linkFile); got != want {
		t.Errorf("resolveLockDBPath(symlink): got %q, want %q", got, want)
	}
	if got := resolveLockDBPath(":memory:"); got != "" {
		t.Errorf("resolveLockDBPath(:memory:): got %q, want empty", got)
	}
}

func TestSelectPassesToPurge(t *testing.T) {
	if got := selectPassesToPurge(nil, nil, 10); len(got) != 0 {
		t.Fatalf("empty candidates: got %v", got)
	}
	if got := selectPassesToPurge([]int64{1, 2}, nil, 0); len(got) != 0 {
		t.Fatalf("zero limit: got %v", got)
	}
	cands := []int64{2, 3, 4, 5, 6, 7}
	refs := map[int64]bool{2: true, 4: true, 99: true}
	if got := selectPassesToPurge(cands, refs, 3); !slices.Equal(got, []int64{3, 5, 6}) {
		t.Fatalf("filtered with limit: got %v, want [3 5 6]", got)
	}
	if got := selectPassesToPurge([]int64{2, 4}, refs, 5); len(got) != 0 {
		t.Fatalf("all referenced: got %v", got)
	}
}

func TestTriageOpenQueriesAvoidMainAndIndexedBy(t *testing.T) {
	msgQ := triageOpenMessagesQuery("1=1")
	convQ := triageOpenConversationsQuery()
	for name, q := range map[string]string{"messages": msgQ, "conversations": convQ} {
		if strings.Contains(q, "main.") {
			t.Errorf("%s query must not qualify main.: %s", name, q)
		}
		if strings.Contains(q, "INDEXED BY") {
			t.Errorf("%s query must not use INDEXED BY: %s", name, q)
		}
		for _, status := range OpenMessageStatuses {
			if !strings.Contains(q, "statut='"+status+"'") {
				t.Errorf("%s query missing status %q: %s", name, status, q)
			}
		}
	}
}
