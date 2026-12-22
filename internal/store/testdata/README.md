# Test data of the store

- `v0_3_2_fixture.sql`: synthetic rows loaded on the 0.3.2 schema (`BASE`, `user_version` 1), so that every data
  migration (26, 30, 31, 32, 34, 37, 39, 41) finds something to move. Fictitious names and `example.com` addresses only.

The golden dumps of the migrated schema and rows (`sqlite_master_v47.golden`, `v0_3_2_migrated.golden`) were removed
with migration 48 (#742): a test that opens a database is no longer extended nor adapted. A new migration is proved by
a pure test written before the code and a trial on a copy of a populated database.
