// Migration 50 (#824): a gap the history backfill fills counts its failed attempts on the ledger row, and records when
// it gave the gap up. Both live on collection_gap, so a fill needs no table of its own. Nothing is backfilled: a gap
// recorded before has no attempt, and no give-up.

package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(50, migrate50GapFill) }

// migrate50GapFill adds the attempt count and the give-up instant of a recorded gap.
func migrate50GapFill(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	if err := addColumn("collection_gap", "fill_attempts",
		"ALTER TABLE collection_gap ADD COLUMN fill_attempts INTEGER NOT NULL DEFAULT 0")(ctx, c, env); err != nil {
		return err
	}
	return addColumn("collection_gap", "fill_given_up_at",
		"ALTER TABLE collection_gap ADD COLUMN fill_given_up_at TEXT")(ctx, c, env)
}
