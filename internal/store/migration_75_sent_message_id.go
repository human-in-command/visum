package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(75, migrate75SentMessageID) }

func migrate75SentMessageID(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	err := addColumn("envoi", "internet_message_id", "ALTER TABLE envoi ADD COLUMN internet_message_id TEXT")(ctx, c, env)
	if err != nil {
		return err
	}
	return execAll(ctx, c,
		"CREATE INDEX IF NOT EXISTS envoi_internet_id ON envoi (internet_message_id)",
		"CREATE INDEX IF NOT EXISTS message_internet_id ON message (internet_message_id)",
		"CREATE INDEX IF NOT EXISTS message_owner_time ON message (recu_le) WHERE de_titulaire=1")
}
