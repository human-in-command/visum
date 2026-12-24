// Migration 67 (visum#929): the spaces the owner attaches a topic to, which say what a key with a reach may name, and
// an index so that "does a message carry this topic" reads one row. No topic there is attached.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(67, migrate67TopicSpaces) }

const sqlTopicSpaces = `CREATE TABLE sujet_espace (
  sujet_id INTEGER NOT NULL REFERENCES sujet(id),
  espace_id INTEGER NOT NULL REFERENCES espace(id),
  PRIMARY KEY (sujet_id, espace_id)
)`

func migrate67TopicSpaces(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	if err := createOnce("sujet_espace", sqlTopicSpaces)(ctx, c, env); err != nil {
		return err
	}
	return execAll(ctx, c, "CREATE INDEX IF NOT EXISTS message_sujet ON message (sujet_id) WHERE sujet_id IS NOT NULL")
}
