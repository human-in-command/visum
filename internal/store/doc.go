// Package store is the persistence layer of Visum: the only code that talks to SQLite.
//
// It owns the connection, the transactions and the numbered, immutable migrations tracked by PRAGMA user_version. The
// Python implementation opens the same database during the migration: a released migration and a stored shape are
// never changed here, only a migration is added.
package store
