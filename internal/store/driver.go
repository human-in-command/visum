// The driver registers the pure-Go SQLite driver (modernc.org/sqlite, BSD-3-Clause) so the Go binary stays
// static and builds with CGO_ENABLED=0 on every system (ADR 0002). This file owns registration and opening
// only: connections, transactions and the numbered migrations live in the store layer above it.

package store

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// DriverName is the name the pure-Go SQLite driver registers itself under.
const DriverName = "sqlite"

// defaultBusyMs is the busy timeout every file database is opened with, in milliseconds: how long a statement waits
// for a lock held by another connection before it fails.
const defaultBusyMs = 30000

// pragmaQuery is the query every file database is opened with. The driver runs each `_pragma` on every new
// connection it makes, so a connection the pool replaces keeps the write-ahead log, the busy timeout and the
// foreign keys (a pragma run once, on the first connection, would be lost with it).
var pragmaQuery = pragmaQueryBusy(defaultBusyMs)

// pragmaQueryBusy is pragmaQuery with a busy timeout of busyMs milliseconds.
func pragmaQueryBusy(busyMs int) string {
	return fmt.Sprintf("_pragma=busy_timeout(%d)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)", busyMs)
}

// FileDSN is the data source name of the database file at path: a `file:` URI carrying the pragmas of
// pragmaQuery, the path escaped so that a `?`, a `#` or a `%` in it stays part of the name.
func FileDSN(path string) string {
	return fileDSNWith(path, pragmaQuery)
}

// FileDSNBusy is FileDSN with a busy timeout of busyMs milliseconds, for a check that must answer in seconds.
func FileDSNBusy(path string, busyMs int) string {
	return fileDSNWith(path, pragmaQueryBusy(busyMs))
}

func fileDSNWith(path, pragmas string) string {
	u := url.URL{Path: filepath.ToSlash(path)}
	return "file:" + u.EscapedPath() + "?" + pragmas
}

// Open opens the SQLite database the data source name designates (a file path, or a DSN of the driver). The
// caller owns the database and closes it.
func Open(dsn string) (*sql.DB, error) {
	db, err := sql.Open(DriverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("open the sqlite store: %w", err)
	}
	return db, nil
}

// OpenMemory opens an in-memory database. It is one connection wide: an in-memory database exists per
// connection, so a second pooled connection would open a second, empty database.
func OpenMemory() (*sql.DB, error) {
	db, err := Open(":memory:")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}
