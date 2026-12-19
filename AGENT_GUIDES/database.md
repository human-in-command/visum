# Database: SQLite Migrations and the Immutable Chain

Visum uses an embedded, zero-dependency, single-chain migration engine tracked via `PRAGMA user_version` in `assistant/noyau/schema.py`. A new database starts from `MIGRATIONS[BASE]` (the 0.3.2 schema) and receives every subsequent migration in order; an existing 0.3.2 database is recognized and renumbered `BASE` before applying later migrations.

- **Never modify a published migration**: once released, every migration (including `BASE`, whose fingerprint is tested) is immutable.
- **Always add migration `N + 1`** in `assistant/noyau/schema.py` for any table, column, index, or constraint change.
- **The Go store follows the same chain** (ADR 0002): the same migration `N + 1` is added to `internal/store` (`LatestVersion`, `chain`) with its parity references (`internal/store/testdata/README.md`). A Go binary refuses a database above its `LatestVersion`.
- **Zero-loss and idempotent**: backfill rows cleanly and preserve foreign keys (`PRAGMA foreign_key_check` must return `0` rows).
- **Required verification**: update the expected schema in `tests/test_schema.py` (runs `depot.migrer` against an in-memory SQL model). Before a release, also test the upgrade on a copy of a populated database.
