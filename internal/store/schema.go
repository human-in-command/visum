// The schema of Visum is one chain of numbered migrations, the same for every installation and shared with the Python
// implementation (assistant/noyau/schema.py), which opens the same database during the migration to Go (ADR 0002).
// This file holds the numbers of the chain and how a database is recognised before any migration touches it: a new
// one, one Visum 0.3.2 created, one already on the chain, or one the chain does not know, which is refused intact.

package store

import (
	"errors"
	"regexp"
	"sort"
	"strings"
)

const (
	// BaseVersion is the first migration of the chain: the schema Visum 0.3.2 shipped, kept byte for byte (BaseSQL).
	BaseVersion = 23
	// LatestVersion is the last migration this code knows. A database above it was migrated by a newer Visum: it is
	// refused, never opened with a schema this code cannot read.
	LatestVersion = 42
	// Version032 is the `user_version` of a database Visum 0.3.2 created: it numbered its schema 1.
	Version032 = 1
)

// BaseSQL is the schema Visum 0.3.2 shipped, migration BaseVersion: a new database receives it, then every later
// migration. It is the text of MIGRATIONS[BASE] of assistant/noyau/schema.py, byte for byte (its SHA-256 is tested).
const BaseSQL = baseSQLHead + baseSQLTail

var (
	// ErrUnknownSchema refuses a database the chain does not know: below BaseVersion and not a 0.3.2 one, or with
	// no version but tables. It is left untouched.
	ErrUnknownSchema = errors.New("database schema version is not part of the migration chain " +
		"(a new database, a Visum 0.3.2 one, or version 23 and above): left untouched")
	// ErrNewerSchema refuses a database a newer Visum migrated past LatestVersion. It is left untouched.
	ErrNewerSchema = errors.New("database schema version is newer than this Visum knows: left untouched")
	// ErrForeignKeyViolations refuses a migration that adds foreign key violations; the migration is rolled back.
	ErrForeignKeyViolations = errors.New("migration adds foreign key violations")
)

// schemaAction is what Migrate does with a database, from its version and its tables.
type schemaAction int

const (
	// actionChain applies every migration above the start version (0: a new database receives BaseSQL first).
	actionChain schemaAction = iota
	// actionRenumber032 renumbers a 0.3.2 database BaseVersion, then applies the migrations above it.
	actionRenumber032
	// actionUnknown refuses a database the chain does not know.
	actionUnknown
	// actionNewer refuses a database above LatestVersion.
	actionNewer
)

// createTablePattern finds the tables a SQL script creates, virtual ones included (schema.tables_creees).
var createTablePattern = regexp.MustCompile(`(?i)CREATE\s+(?:VIRTUAL\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?"?(\w+)"?`)

// tablesCreated returns the names of the tables a SQL script creates, sorted. Pure.
func tablesCreated(script string) []string {
	seen := map[string]bool{}
	for _, m := range createTablePattern.FindAllStringSubmatch(script, -1) {
		seen[m[1]] = true
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// tables032 are the tables of the 0.3.2 schema: a database at Version032 holding all of them is a 0.3.2 one.
var tables032 = tablesCreated(BaseSQL)

// recognize says what Migrate does with a database at version (`PRAGMA user_version`) holding tables, and the
// version the chain starts from (schema.reconnaitre, plus the refusal of a newer database). Pure.
func recognize(version int64, tables []string) (schemaAction, int64) {
	held := map[string]bool{}
	for _, t := range tables {
		if !strings.HasPrefix(t, "sqlite_") {
			held[t] = true
		}
	}
	if version > LatestVersion {
		return actionNewer, version
	}
	if version == 0 {
		if len(held) == 0 {
			return actionChain, 0
		}
		return actionUnknown, 0
	}
	if version == Version032 && holdsAll(held, tables032) {
		return actionRenumber032, BaseVersion
	}
	if version < BaseVersion {
		return actionUnknown, version
	}
	return actionChain, version
}

// holdsAll reports whether every name of want is in held.
func holdsAll(held map[string]bool, want []string) bool {
	for _, name := range want {
		if !held[name] {
			return false
		}
	}
	return true
}
