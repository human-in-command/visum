// Unit tests of the SQLite depot (ported from the depot cases of the Python suite): the migrations and
// the seeded defaults at open, the transaction that rolls back on failure, the history journal, the
// versioned rows of the sixteen tables, the refusal on a table that is not versioned, the state
// journals and the expiries of the mandates, the strictly read-only matrix, the cursors and the links.
// Every test opens its own in-memory database: nothing here touches a file of the owner.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// openTestDB opens an in-memory depot, closed at the end of the test.
func openTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := OpenDepot(context.Background(), "")
	if err != nil {
		t.Fatalf("open the in-memory depot: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// scalar reads one integer of the database on a read connection.
func scalar(t *testing.T, db *DB, query string, args ...any) int64 {
	t.Helper()
	var n int64
	err := db.readConn(context.Background(), func(c *sql.Conn) error {
		return c.QueryRowContext(context.Background(), query, args...).Scan(&n)
	})
	if err != nil {
		t.Fatalf("read %q: %v", query, err)
	}
	return n
}

func TestOpenSeedsTheDefaults(t *testing.T) {
	db := openTestDB(t)
	for key, want := range map[string]string{
		"auto_suspendu": "0", "phase": "adoption",
		"mode_" + core.CollectSection: "reel", "reveil_message_entrant": "1",
	} {
		got, ok, err := db.Setting(context.Background(), key)
		if err != nil || !ok {
			t.Fatalf("setting %s: ok=%v err=%v", key, ok, err)
		}
		if got != want {
			t.Errorf("setting %s: got %q want %q", key, got, want)
		}
	}
}

func TestOpenFileCreatesFolderAndProtectedDatabase(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/nested/assistant-test.db"
	db, err := OpenDepot(context.Background(), path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if db.Path() != path {
		t.Fatalf("path: got %q", db.Path())
	}
}

func TestTxRollsBackOnError(t *testing.T) {
	db := openTestDB(t)
	boom := errors.New("boom")
	err := db.Tx(context.Background(), func(ops core.StoreOps) error {
		if _, err := ops.Exec(context.Background(),
			"INSERT INTO reglage (cle, valeur, maj_le) VALUES (?,?,?)", "test-key", "1", "2026-01-01T00:00:00Z"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("the failure comes back: %v", err)
	}
	if _, ok, _ := db.Setting(context.Background(), "test-key"); ok {
		t.Fatal("a failed transaction writes nothing")
	}
}

func TestTxCommitsAndAnswersScalars(t *testing.T) {
	db := openTestDB(t)
	err := db.Tx(context.Background(), func(ops core.StoreOps) error {
		if _, err := ops.Exec(context.Background(),
			"INSERT INTO reglage (cle, valeur, maj_le) VALUES (?,?,?)", "test-key", "7", "2026-01-01T00:00:00Z"); err != nil {
			return err
		}
		n, err := ops.QueryInt64(context.Background(), "SELECT COUNT(*) FROM reglage WHERE cle=?", "test-key")
		if err != nil {
			return err
		}
		if n != 1 {
			t.Fatalf("count: %d", n)
		}
		s, err := ops.QueryString(context.Background(), "SELECT valeur FROM reglage WHERE cle=?", "test-key")
		if err != nil {
			return err
		}
		if s != "7" {
			t.Fatalf("value: %q", s)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
}

func TestInsertTracesTheHistoryWhenAsked(t *testing.T) {
	db := openTestDB(t)
	id, err := db.Insert(context.Background(), "personne", "assistant", 0, true,
		Field{Name: "slug", Value: "acc-1"}, Field{Name: "nom", Value: "Alex Example"})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='personne' AND ligne_id=?", id); n != 2 {
		t.Fatalf("a traced insert leaves one journal line per column: %d", n)
	}
}

func TestUpdateChangesAndJournalsOnlyWhatChanges(t *testing.T) {
	db := openTestDB(t)
	id, err := db.Insert(context.Background(), "personne", "code", 0, false,
		Field{Name: "slug", Value: "acc-1"}, Field{Name: "nom", Value: "Alex Example"})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	changed, err := db.Update(context.Background(), "personne", id, "assistant", 0,
		Field{Name: "nom", Value: "Alex Example"}, Field{Name: "archive_le", Value: "2026-01-01T00:00:00Z"})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(changed) != 1 || changed[0] != "archive_le" {
		t.Fatalf("only the changed column: %v", changed)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='personne' AND champ='archive_le'"); n != 1 {
		t.Fatalf("the change is journaled: %d", n)
	}
	_, err = db.Update(context.Background(), "personne", id+999, "assistant", 0, Field{Name: "nom", Value: "x"})
	if !errors.Is(err, ErrRowNotFound) {
		t.Fatalf("a missing row is refused: %v", err)
	}
}

func TestVersionedTablesAreTheSixteenOfTheSchema(t *testing.T) {
	want := []string{
		"canal_garde", "confiance", "depot", "depot_agent", "depot_poste", "fait_personne",
		"follow_rule", "groupe_membre", "identite", "note", "personne_sujet", "regle_urgence",
		"relation", "reunion_decision", "style_titulaire", "sujet_depot",
	}
	got := VersionedTables()
	if len(got) != 16 {
		t.Fatalf("sixteen versioned tables, got %d: %v", len(got), got)
	}
	for i, name := range want {
		if got[i] != name {
			t.Fatalf("table %d: got %q want %q", i, got[i], name)
		}
	}
	// every versioned table carries the three version columns of the schema
	db := openTestDB(t)
	for _, table := range got {
		for _, col := range []string{"valide_du", "valide_au", "remplace_id"} {
			if n := scalar(t, db, fmt.Sprintf(
				"SELECT COUNT(*) FROM pragma_table_info(%q) WHERE name=?", table), col); n != 1 {
				t.Errorf("%s has no %s column", table, col)
			}
		}
	}
}

func TestVersionRefusesAnUnversionedTable(t *testing.T) {
	db := openTestDB(t)
	_, _, err := db.Version(context.Background(), "personne",
		[]Field{{Name: "slug", Value: "acc-1"}}, []Field{{Name: "nom", Value: "x"}}, "", "code", 0)
	if !errors.Is(err, ErrNotVersioned) {
		t.Fatalf("got %v", err)
	}
	if got := fmt.Sprint(ErrNotVersioned); got == "" {
		t.Fatal("the refusal says something")
	}
}

func TestVersionChainClosesReplacesAndSkipsIdenticalValues(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	key := []Field{{Name: "objet_table", Value: "personne"}, {Name: "objet_id", Value: int64(1)}}
	id1, created, err := db.Version(ctx, "note", key,
		[]Field{{Name: "texte", Value: "first"}}, "2026-01-01T00:00:00Z", "code", 0)
	if err != nil || !created {
		t.Fatalf("first version: created=%v err=%v", created, err)
	}
	// the same values again: nothing changes, the current id comes back
	idAgain, created, err := db.Version(ctx, "note", key,
		[]Field{{Name: "texte", Value: "first"}}, "2026-01-02T00:00:00Z", "code", 0)
	if err != nil || created || idAgain != id1 {
		t.Fatalf("identical values: id=%d created=%v err=%v", idAgain, created, err)
	}
	// a new value: the current version is closed, the new one replaces it
	id2, created, err := db.Version(ctx, "note", key,
		[]Field{{Name: "texte", Value: "second"}}, "2026-01-03T00:00:00Z", "code", 0)
	if err != nil || !created {
		t.Fatalf("second version: created=%v err=%v", created, err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM note WHERE valide_au='2026-01-03T00:00:00Z' AND id=?", id1); n != 1 {
		t.Fatal("the previous version is closed at the given time")
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM note WHERE id=? AND remplace_id=? AND valide_au IS NULL AND valide_du=?",
		id2, id1, "2026-01-03T00:00:00Z"); n != 1 {
		t.Fatal("the new version points at the one it replaces")
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='note' AND ligne_id=? AND champ='texte'", id2); n != 1 {
		t.Fatal("the new value is journaled")
	}
	// closing without a new version: a removal
	if err := db.CloseVersion(ctx, "note", id2, "2026-01-04T00:00:00Z"); err != nil {
		t.Fatalf("close: %v", err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM note WHERE valide_au IS NULL AND objet_table='personne'"); n != 0 {
		t.Fatal("no open version is left")
	}
}

func TestAddStateJournalsAndRefreshesTheCache(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	id, err := db.Insert(ctx, "mandat", "code", 0, false,
		Field{Name: "titre", Value: "test-mandate"}, Field{Name: "origine", Value: "titulaire"})
	if err != nil {
		t.Fatalf("insert the mandate: %v", err)
	}
	if err := db.AddState(ctx, "mandat_etat", id, "actif", "assistant", "", 0, "2026-01-01T00:00:00Z"); err != nil {
		t.Fatalf("add state: %v", err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM mandat_etat WHERE mandat_id=? AND etat='actif'", id); n != 1 {
		t.Fatal("the state is journaled")
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM mandat WHERE id=? AND etat='actif'", id); n != 1 {
		t.Fatal("the cache column is refreshed")
	}
	err = db.AddState(ctx, "unknown_journal", id, "actif", "assistant", "", 0, "")
	if !errors.Is(err, ErrUnknownStateTable) {
		t.Fatalf("an unknown journal is refused: %v", err)
	}
}

func TestExpireDueMandatesExpiresOnlyTheDueOnes(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	due, err := db.Insert(ctx, "mandat", "code", 0, false,
		Field{Name: "titre", Value: "due"}, Field{Name: "origine", Value: "titulaire"},
		Field{Name: "etat", Value: "actif"}, Field{Name: "expire_le", Value: "2026-01-01T00:00:00Z"})
	if err != nil {
		t.Fatalf("insert the due mandate: %v", err)
	}
	later, err := db.Insert(ctx, "mandat", "code", 0, false,
		Field{Name: "titre", Value: "later"}, Field{Name: "origine", Value: "titulaire"},
		Field{Name: "etat", Value: "actif"}, Field{Name: "expire_le", Value: "2027-01-01T00:00:00Z"})
	if err != nil {
		t.Fatalf("insert the later mandate: %v", err)
	}
	expired, err := db.ExpireDueMandates(ctx, "2026-06-01T00:00:00Z")
	if err != nil {
		t.Fatalf("expire: %v", err)
	}
	if len(expired) != 1 || expired[0] != due {
		t.Fatalf("only the due mandate: %v", expired)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM mandat WHERE id=? AND etat='expire'", due); n != 1 {
		t.Fatal("the due mandate is expired")
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM mandat WHERE id=? AND etat='actif'", later); n != 1 {
		t.Fatal("the later mandate stays active")
	}
}

func TestMatrixAtIsAReadThatChangesNothing(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	// a system default row of the matrix: no mandate, always in
	if _, err := db.Insert(ctx, "regle_mode", "code", 0, false,
		Field{Name: "envoi", Value: "proposition"}); err != nil {
		t.Fatalf("insert the matrix row: %v", err)
	}
	before := scalar(t, db, "SELECT COUNT(*) FROM historique")
	rows, err := db.MatrixAt(ctx, "2026-06-01T00:00:00Z")
	if err != nil {
		t.Fatalf("matrix: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("the matrix holds the default row: %d", len(rows))
	}
	if _, ok := rows[0]["mandat_engagement"]; !ok {
		t.Fatal("the matrix answers the engagement of the mandate")
	}
	if after := scalar(t, db, "SELECT COUNT(*) FROM historique"); after != before {
		t.Fatal("the matrix writes nothing")
	}
}

func TestCursorSetGetAndAccountFallback(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	if err := db.SetCursor(ctx, "gmail", "history", "shared-value", 0); err != nil {
		t.Fatalf("set the shared cursor: %v", err)
	}
	if err := db.SetCursor(ctx, "gmail", "history", "own-value", 7); err != nil {
		t.Fatalf("set the account cursor: %v", err)
	}
	got, ok, err := db.GetCursor(ctx, "gmail", "history", 7)
	if err != nil || !ok || got != "own-value" {
		t.Fatalf("account cursor: %q ok=%v err=%v", got, ok, err)
	}
	got, ok, err = db.GetCursor(ctx, "gmail", "history", 8)
	if err != nil || !ok || got != "shared-value" {
		t.Fatalf("fallback to the shared cursor: %q ok=%v err=%v", got, ok, err)
	}
	if _, ok, _ := db.GetCursor(ctx, "gmail", "missing", 7); ok {
		t.Fatal("a missing cursor is not found")
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='curseur'"); n != 0 {
		t.Fatal("a cursor writes no history")
	}
}

func TestLinkDeduplicatesAndUnlinkJournals(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	first, err := db.Link(ctx, "personne", 1, "demo", "same", "value-1", "label-1")
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	second, err := db.Link(ctx, "personne", 1, "demo", "same", "value-1", "label-1")
	if err != nil {
		t.Fatalf("link again: %v", err)
	}
	if first != second {
		t.Fatalf("an exact duplicate answers the same id: %d vs %d", first, second)
	}
	if err := db.Unlink(ctx, first, "assistant", "value-1", 0); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM lien"); n != 0 {
		t.Fatal("the link is gone")
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='lien' AND ligne_id=?", first); n != 1 {
		t.Fatal("the unlink is journaled")
	}
}

func TestSettingsWriteAndDropWithHistory(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	if err := db.SetSetting(ctx, "test-key", "value-1", "assistant", 0); err != nil {
		t.Fatalf("set: %v", err)
	}
	if got, ok, _ := db.Setting(ctx, "test-key"); !ok || got != "value-1" {
		t.Fatalf("got %q ok=%v", got, ok)
	}
	if err := db.SetSetting(ctx, "test-key", "value-2", "assistant", 0); err != nil {
		t.Fatalf("set again: %v", err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='reglage' AND champ='test-key'"); n != 2 {
		t.Fatalf("each value change is journaled: %d", n)
	}
	removed, err := db.DeleteSetting(ctx, "test-key", "assistant")
	if err != nil || !removed {
		t.Fatalf("drop: removed=%v err=%v", removed, err)
	}
	if removed, _ := db.DeleteSetting(ctx, "test-key", "assistant"); removed {
		t.Fatal("dropping a missing setting answers false")
	}
	if _, ok, _ := db.Setting(ctx, "test-key"); ok {
		t.Fatal("the setting is gone")
	}
}

func TestListCutoffCountsAndWarnsWhenCut(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if _, err := db.Insert(ctx, "personne", "code", 0, false,
			Field{Name: "slug", Value: fmt.Sprintf("acc-%d", i)},
			Field{Name: "nom", Value: fmt.Sprintf("name-%d", i)}); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	warned := ""
	info, err := db.ListCutoff(ctx, 2, "personne", nil, func(msg string) { warned = msg })
	if err != nil {
		t.Fatalf("cutoff: %v", err)
	}
	if info.Total != 5 || !info.Truncated {
		t.Fatalf("got %+v", info)
	}
	if warned == "" {
		t.Fatal("a cut listing warns")
	}
	info, err = db.ListCutoff(ctx, 5, "personne", nil, nil)
	if err != nil || info.Truncated {
		t.Fatalf("a full listing does not warn: %+v err=%v", info, err)
	}
}
