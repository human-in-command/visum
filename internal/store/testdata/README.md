# Parity references of the store

The Go migrations must leave a database exactly as the Python ones (`assistant/noyau/schema.py`, `depot.migrer`) do.
These files are the Python result, produced once by the Python implementation on throwaway databases and compared by
`schema_test.go`:

- `sqlite_master_v42.golden`: `sqlite_master` of a new database migrated to 42, ordered by type and name, one entry
  as `type|name|tbl_name` then its `sql` (`NULL` for an automatic index). The text of the four FTS5 shadow tables
  belongs to the SQLite version, not to the migrations: it is written `<fts5 shadow>`.
- `v0_3_2_fixture.sql`: synthetic rows loaded on the 0.3.2 schema (`BASE`, `user_version` 1), so that every data
  migration (26, 30, 31, 32, 34, 37, 39, 41) finds something to move. Fictitious names and `example.com` addresses only.
- `v0_3_2_migrated.golden`: every row of every table (the full-text index aside) after migrating that fixture to 42,
  by table name then rowid; a value is `NULL`, an integer, `x'…'` for a blob, or a quoted text. A time the migration
  wrote (any `YYYY-MM-DDTHH:MM:SSZ` outside 2025, the year of the fixture) is `<now>`.

A new migration changes these files in the same change as the migration itself: make the two databases with the
Python `depot.migrer` (a new one; the 0.3.2 schema, `PRAGMA user_version=1`, then the fixture), and write them in the
formats above.
