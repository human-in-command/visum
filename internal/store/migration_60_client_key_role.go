// Migration 60 (#795): the role of a client key. The keys issued before keep what they could do, `owner`; the column
// defaults to the empty role, which is refused everything, so that no writer gets `owner` by leaving it out.

package store

import (
	"context"
	"database/sql"
	"strings"
)

func init() { registerMigration(60, migrate60ClientKeyRole) }

func migrate60ClientKeyRole(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	table, err := tableSQL(ctx, c, "client_key")
	if err != nil || strings.Contains(table, "role TEXT") {
		return err
	}
	return execAll(ctx, c,
		"ALTER TABLE client_key ADD COLUMN role TEXT NOT NULL DEFAULT ''",
		"UPDATE client_key SET role='owner'")
}
