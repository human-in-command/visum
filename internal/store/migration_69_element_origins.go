// Migration 69 (visum#930): where the elements of a person card come from, one row for each origin known: the key with
// a reach that wrote it, the space it was put in, the account it was collected from, or common to every agent. Nothing is guessed of the past: a base
// starts with no row, and an element with none and no origin of its own is shown to no key with a reach.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(69, migrate69ElementOrigins) }

const sqlElementOrigin = `CREATE TABLE element_origine (
  id INTEGER PRIMARY KEY,
  cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  table_nom TEXT NOT NULL,
  ligne_id INTEGER NOT NULL,
  client_key_id INTEGER REFERENCES client_key(id),
  espace_id INTEGER REFERENCES espace(id),
  compte_id INTEGER REFERENCES compte(id),
  commun INTEGER NOT NULL DEFAULT 0 CHECK (commun IN (0,1)),
  CHECK ((client_key_id IS NOT NULL) + (espace_id IS NOT NULL) + (compte_id IS NOT NULL) + commun = 1)
)`

const sqlElementOriginIndex = "CREATE UNIQUE INDEX element_origine_u ON element_origine " +
	"(table_nom, ligne_id, IFNULL(client_key_id,0), IFNULL(espace_id,0), IFNULL(compte_id,0), commun)"

// originTables are the tables whose rows have an origin. `personne` stands for the category and nature of a card.
var originTables = []string{"fait_personne", "confiance", "note", "personne_alias", "personne_sujet", "relation",
	"identite", "personne"}

// originForgetTrigger drops the origins of a deleted row: SQLite may give its id to the next one.
func originForgetTrigger(table string) string {
	return "CREATE TRIGGER IF NOT EXISTS element_origine_" + table + "_ad AFTER DELETE ON " + table +
		" BEGIN DELETE FROM element_origine WHERE table_nom='" + table + "' AND ligne_id=OLD.id; END"
}

func migrate69ElementOrigins(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	if err := createOnce("element_origine", sqlElementOrigin, sqlElementOriginIndex)(ctx, c, env); err != nil {
		return err
	}
	for _, table := range originTables {
		if err := execAll(ctx, c, originForgetTrigger(table)); err != nil {
			return err
		}
	}
	return nil
}
