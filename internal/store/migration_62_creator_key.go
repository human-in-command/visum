// Migration 62 (#796): the client key that created a pre-flight, a proposal or a send. NULL is a row without a creating
// key: written before this migration, or by a call no key authenticated.

package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(62, migrate62CreatorKey) }

func migrate62CreatorKey(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	for _, table := range creatorKeyTables {
		add := addColumn(table, creatorKeyColumn,
			"ALTER TABLE "+table+" ADD COLUMN "+creatorKeyColumn+" INTEGER REFERENCES client_key(id)")
		if err := add(ctx, c, env); err != nil {
			return err
		}
	}
	return nil
}
