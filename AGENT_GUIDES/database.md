# Database: SQLite Migrations and the Immutable Chain

Visum uses an embedded, single-chain migration engine tracked via `PRAGMA user_version` in `internal/store/`, on the pure-Go SQLite driver `modernc.org/sqlite`. A new database starts from `BaseSQL` (the 0.3.2 schema) and receives every subsequent migration in order; an existing 0.3.2 database is recognized and renumbered `BaseVersion` before applying later migrations. A database above `LatestVersion`, or one the chain does not know, is refused and left intact.

- **Never modify a published migration**: once released, every migration (including the base) is immutable.
- **Always add migration `N + 1`** for any table, column, index, or constraint change, in one new file `internal/store/migration_NN_<what>.go` (header comment saying why it exists) whose `init` calls `registerMigration(NN, apply)`. Do not edit `LatestVersion` nor the chain: the registry (`migration_registry.go`) sorts the steps and derives `LatestVersion` from the last one. The released steps stay in `migrations.go`. References: `internal/store/testdata/README.md`.
- **The chain is checked before it runs**: `checkChain` (pure, `migration_registry_test.go`) refuses a gap, a duplicate, a version at or below `BaseVersion`, or a step with nothing to apply; `Migrate` refuses to run a broken chain.
- **Zero-loss and idempotent**: backfill rows cleanly and preserve foreign keys (`PRAGMA foreign_key_check` must return `0` rows).
- **Required verification**: update the expected shape in the schema tests (`internal/store/schema_test.go`: the index, view and trigger names and counts of `assertShape`). There are no golden dumps since migration 48 (#742). Before a release, also test the upgrade on a copy of a populated database.
