# Database: SQLite Migrations and the Immutable Chain

Visum uses an embedded, single-chain migration engine tracked via `PRAGMA user_version` in `internal/store/`, on the pure-Go SQLite driver `modernc.org/sqlite`. A new database starts from `BaseSQL` (the 0.3.2 schema) and receives every subsequent migration in order; an existing 0.3.2 database is recognized and renumbered `BaseVersion` before applying later migrations. A database above `LatestVersion`, or one the chain does not know, is refused and left intact.

- **Never modify a published migration**: once released, every migration (including the base) is immutable.
- **Always add migration `N + 1`** for any table, column, index, or constraint change: add the step to the chain (`migrations.go` and `migrations_*.go`) and raise `LatestVersion` in `schema.go`. References: `internal/store/testdata/README.md`.
- **Zero-loss and idempotent**: backfill rows cleanly and preserve foreign keys (`PRAGMA foreign_key_check` must return `0` rows).
- **Required verification**: update the expected schema in the schema tests (`internal/store/schema_test.go` and its golden files). Before a release, also test the upgrade on a copy of a populated database.
