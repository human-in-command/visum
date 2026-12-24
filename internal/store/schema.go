// One chain of numbered migrations, shared with the Python implementation (assistant/noyau/schema.py), which
// opens the same database (ADR 0002). A database the chain does not know is refused intact.

package store

import (
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const (
	// The schema Visum 0.3.2 shipped, kept byte for byte (BaseSQL).
	BaseVersion = 23
	// Visum 0.3.2 numbered its schema 1.
	Version032 = 1
)

// Byte for byte MIGRATIONS[BASE] of assistant/noyau/schema.py: its SHA-256 is tested.
const BaseSQL = baseSQLHead + baseSQLTail

var (
	// A database the chain does not know is left untouched.
	ErrUnknownSchema = errors.New("database schema version is not part of the migration chain " +
		"(a new database, a Visum 0.3.2 one, or version 23 and above): left untouched")
	// A newer database is left untouched.
	ErrNewerSchema = errors.New(core.NewerSchemaReason + ": left untouched")
	// The migration that adds them is rolled back.
	ErrForeignKeyViolations = errors.New("migration adds foreign key violations")
)

type schemaAction int

const (
	// Start version 0: a new database receives BaseSQL first.
	actionChain schemaAction = iota
	actionRenumber032
	actionUnknown
	actionNewer
)

var createTablePattern = regexp.MustCompile(`(?i)CREATE\s+(?:VIRTUAL\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?"?(\w+)"?`)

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

var tables032 = tablesCreated(BaseSQL)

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

func holdsAll(held map[string]bool, want []string) bool {
	for _, name := range want {
		if !held[name] {
			return false
		}
	}
	return true
}
