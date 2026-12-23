// Migration 64 (visum#892): the messages of a case are found by an index. The condition that hides the sealed-only cases
// (sealedOnlyCaseIDsSQL) read every message once per case.

package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(64, migrate64MessageCaseIndex) }

func migrate64MessageCaseIndex(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	return execAll(ctx, c,
		"CREATE INDEX IF NOT EXISTS message_dossier ON message (dossier_id) WHERE dossier_id IS NOT NULL")
}
