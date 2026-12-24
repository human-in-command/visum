// modernc.org/sqlite is pure Go: the binary stays static and builds with CGO_ENABLED=0 (ADR 0002).

package store

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

const DriverName = "sqlite"

// Milliseconds a statement waits for a lock held by another connection before it fails.
const defaultBusyMs = 30000

// The driver runs each `_pragma` on every new connection, so a connection the pool replaces keeps the
// write-ahead log, the busy timeout and the foreign keys (a pragma run once would be lost with it).
var pragmaQuery = pragmaQueryBusy(defaultBusyMs)

func pragmaQueryBusy(busyMs int) string {
	return fmt.Sprintf("_pragma=busy_timeout(%d)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)", busyMs)
}

// The path is escaped so that a `?`, a `#` or a `%` in it stays part of the name.
func FileDSN(path string) string {
	return fileDSNWith(path, pragmaQuery)
}

// For a check that must answer in seconds.
func FileDSNBusy(path string, busyMs int) string {
	return fileDSNWith(path, pragmaQueryBusy(busyMs))
}

func fileDSNWith(path, pragmas string) string {
	u := url.URL{Path: filepath.ToSlash(path)}
	return "file:" + u.EscapedPath() + "?" + pragmas
}

func Open(dsn string) (*sql.DB, error) {
	db, err := sql.Open(DriverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("open the sqlite store: %w", err)
	}
	return db, nil
}

// One connection wide: an in-memory database exists per connection, so a second one would be empty.
func OpenMemory() (*sql.DB, error) {
	db, err := Open(":memory:")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}
