package store

import (
	"database/sql"
	"math"
	"testing"
)

// openMemoryDB is an in-memory database for the test, closed when the test ends.
func openMemoryDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := OpenMemory()
	if err != nil {
		t.Fatalf("open an in-memory store: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close the in-memory store: %v", err)
		}
	})
	return db
}

// mustExec runs one statement, which the test expects to hold.
func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

// queryInt reads the one integer one query answers.
func queryInt(t *testing.T, db *sql.DB, query string, args ...any) int64 {
	t.Helper()
	var value int64
	if err := db.QueryRow(query, args...).Scan(&value); err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return value
}

func TestDriverNameAndOpenMemory(t *testing.T) {
	if DriverName != "sqlite" {
		t.Errorf("driver name: got %q, want %q", DriverName, "sqlite")
	}
	db := openMemoryDB(t)
	if err := db.Ping(); err != nil {
		t.Errorf("ping an opened in-memory store: %v", err)
	}
}

func TestFTS5AndBM25(t *testing.T) {
	db := openMemoryDB(t)
	mustExec(t, db, `CREATE VIRTUAL TABLE docs USING fts5(body)`)
	mustExec(t, db, `INSERT INTO docs(rowid, body) VALUES (?, ?)`, 1, "the quick brown fox")
	mustExec(t, db, `INSERT INTO docs(rowid, body) VALUES (?, ?)`, 2, "the lazy dog sleeps")

	// bm25 ranks the matches: the ranking runs, and the row that holds the term is the one it returns.
	if got := queryInt(t, db, `SELECT count(*) FROM docs WHERE docs MATCH ?`, "quick"); got != 1 {
		t.Errorf("matches for %q: got %d, want 1", "quick", got)
	}
	var rank float64
	if err := db.QueryRow(`SELECT bm25(docs) FROM docs WHERE docs MATCH ?`, "quick").Scan(&rank); err != nil {
		t.Fatalf("bm25 rank: %v", err)
	}
	if math.IsNaN(rank) || math.IsInf(rank, 0) {
		t.Errorf("bm25 rank is not a number: %v", rank)
	}

	rows, err := db.Query(`SELECT rowid FROM docs WHERE docs MATCH ? ORDER BY bm25(docs)`, "quick")
	if err != nil {
		t.Fatalf("ranked search: %v", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Errorf("close ranked search: %v", err)
		}
	}()
	var found []int64
	for rows.Next() {
		var rowid int64
		if err := rows.Scan(&rowid); err != nil {
			t.Fatalf("scan a ranked row: %v", err)
		}
		found = append(found, rowid)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("ranked search: %v", err)
	}
	if len(found) != 1 || found[0] != 1 {
		t.Errorf("ranked search for %q: got %v, want [1]", "quick", found)
	}
}

func TestJSONValid(t *testing.T) {
	db := openMemoryDB(t)
	for _, c := range []struct {
		text string
		want int64
	}{
		{`{"answer": 42}`, 1},
		{`[1, 2, 3]`, 1},
		{"not json", 0},
		{`{"answer":`, 0},
	} {
		if got := queryInt(t, db, `SELECT json_valid(?)`, c.text); got != c.want {
			t.Errorf("json_valid(%q): got %d, want %d", c.text, got, c.want)
		}
	}
}

func TestUserVersionPragma(t *testing.T) {
	db := openMemoryDB(t)
	if got := queryInt(t, db, `PRAGMA user_version`); got != 0 {
		t.Errorf("fresh user_version: got %d, want 0", got)
	}
	mustExec(t, db, `PRAGMA user_version = 7`)
	if got := queryInt(t, db, `PRAGMA user_version`); got != 7 {
		t.Errorf("user_version after setting it: got %d, want 7", got)
	}
}
