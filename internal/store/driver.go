// The driver registers the pure-Go SQLite driver (modernc.org/sqlite, BSD-3-Clause) so the Go binary stays
// static and builds with CGO_ENABLED=0 on every system (ADR 0002). This file owns registration and opening
// only: connections, transactions and the numbered migrations live in the store layer above it.

package store

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// DriverName is the name the pure-Go SQLite driver registers itself under.
const DriverName = "sqlite"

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
