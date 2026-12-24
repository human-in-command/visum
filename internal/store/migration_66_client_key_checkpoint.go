// Migration 66 (visum#912): each client key subscribed to checkpoint wake-ups gets its own checkpoint cursor, so that one
// agent closing a checkpoint hides nothing from another. The keys already subscribed to them start at the shared cursor;
// with none the table stays empty and nothing changes.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

func init() { registerMigration(66, migrate66ClientKeyCheckpoint) }

const sqlClientKeyCheckpoint = `CREATE TABLE client_key_checkpoint (
  client_key_id INTEGER PRIMARY KEY REFERENCES client_key(id),
  previous_at TEXT,
  closed TEXT
)`

// sharedCursorSQL is the two values of the shared checkpoint cursor, as columns.
const sharedCursorSQL = "(SELECT valeur FROM main.curseur WHERE systeme='assistant' AND compte_id=0 " +
	"AND cle='point_precedent'), (SELECT valeur FROM main.curseur WHERE systeme='assistant' AND compte_id=0 " +
	"AND cle='point_clos')"

// migrate66ClientKeyCheckpoint adds the table and seeds it, so a second run changes nothing.
func migrate66ClientKeyCheckpoint(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	if err := createOnce("client_key_checkpoint", sqlClientKeyCheckpoint)(ctx, c, env); err != nil {
		return err
	}
	return execAll(ctx, c, "INSERT OR IGNORE INTO client_key_checkpoint (client_key_id, previous_at, closed) "+
		"SELECT DISTINCT client_key_id, "+sharedCursorSQL+" FROM wake_subscription "+
		"WHERE axis='"+core.SubscriptionReason+"' AND value='"+core.WakeupCheckpoint+"'")
}
