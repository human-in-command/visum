// Migration 52 (#824; 50 and 51 are taken by #833 and #834): a gap the history backfill fills counts its failed
// attempts on the ledger row, records when it gave the gap up, and keeps the wake-up candidates of its pages until
// the planner runs. The candidates are stored in the transaction of their page, so a fill cut between two runs still
// plans every message it read. Nothing is backfilled: a gap recorded before has no attempt, no give-up and no candidate.

package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(52, migrate52GapFill) }

// sqlGapWakeup is the candidate table: one JSON wake-up candidate per message of a gap, removed with the gap's
// filled_at.
const sqlGapWakeup = `CREATE TABLE collection_gap_wakeup (
	gap_id INTEGER NOT NULL REFERENCES collection_gap(id),
	message_id INTEGER NOT NULL,
	payload TEXT NOT NULL,
	PRIMARY KEY (gap_id, message_id)
)`

// migrate52GapFill adds the attempt count, the give-up instant and the candidate table of a recorded gap.
func migrate52GapFill(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	if err := addColumn("collection_gap", "fill_attempts",
		"ALTER TABLE collection_gap ADD COLUMN fill_attempts INTEGER NOT NULL DEFAULT 0")(ctx, c, env); err != nil {
		return err
	}
	if err := addColumn("collection_gap", "fill_given_up_at",
		"ALTER TABLE collection_gap ADD COLUMN fill_given_up_at TEXT")(ctx, c, env); err != nil {
		return err
	}
	return createOnce("collection_gap_wakeup", sqlGapWakeup)(ctx, c, env)
}
