// Migration 71 (visum#961): a follow-up rule may belong to one client key, and what such rules decided for a message
// is kept beside it, one line for each key they touch. The message itself keeps the level of the common rules.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(71, migrate71KeyFollow) }

const sqlKeyFollow = `CREATE TABLE message_key_follow (
  message_id INTEGER NOT NULL REFERENCES message(id),
  client_key_id INTEGER NOT NULL REFERENCES client_key(id),
  urgence TEXT NOT NULL,
  regle_suivi_id INTEGER NOT NULL,
  silencieux INTEGER NOT NULL CHECK (silencieux IN (0,1)),
  entrant INTEGER NOT NULL CHECK (entrant IN (0,1)),
  a_qualifier INTEGER NOT NULL CHECK (a_qualifier IN (0,1)),
  PRIMARY KEY (message_id, client_key_id)
)`

func migrate71KeyFollow(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	if err := addColumn("follow_rule", "client_key_id",
		"ALTER TABLE follow_rule ADD COLUMN client_key_id INTEGER REFERENCES client_key(id)")(ctx, c, env); err != nil {
		return err
	}
	return createOnce("message_key_follow", sqlKeyFollow)(ctx, c, env)
}
