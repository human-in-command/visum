// Migration 56 (visum#807): whether a message names the owner is kept, so that triage reads what the
// collection did. NULL when the source does not tell, and for the messages stored before.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"
)

func init() { registerMigration(56, migrate56MessageMentionsOwner) }

func migrate56MessageMentionsOwner(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	table, err := tableSQL(ctx, c, "message")
	if err != nil || strings.Contains(table, "mentionne_titulaire") {
		return err
	}
	return execAll(ctx, c,
		"ALTER TABLE message ADD COLUMN mentionne_titulaire INTEGER CHECK (mentionne_titulaire IN (0,1))")
}
