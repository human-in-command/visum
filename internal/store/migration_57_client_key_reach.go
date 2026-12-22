// Migration 57 (#721): the reach of a client key, one row per space or account the key may read, never both on one
// row. A key with no row is unrestricted, so the keys issued before keep reading everything.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

func init() { registerMigration(57, createOnce("client_key_reach", sqlClientKeyReach)) }

const sqlClientKeyReach = `CREATE TABLE client_key_reach (
  id INTEGER PRIMARY KEY, client_key_id INTEGER NOT NULL REFERENCES client_key(id),
  espace_id INTEGER REFERENCES espace(id), compte_id INTEGER REFERENCES compte(id),
  CHECK ((espace_id IS NULL) <> (compte_id IS NULL))
)`
