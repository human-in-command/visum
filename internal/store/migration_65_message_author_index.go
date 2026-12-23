// Migration 65 (visum#892): the messages of an author are found by an index. Without it the condition that hides the
// sealed persons read every message at each query that carries it, and the view of the people (v_index) read every
// message once per person for their last interaction.

package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(65, migrate65MessageAuthorIndex) }

func migrate65MessageAuthorIndex(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	return execAll(ctx, c,
		"CREATE INDEX IF NOT EXISTS message_auteur ON message (auteur_personne_id, canal_id, statut)")
}
