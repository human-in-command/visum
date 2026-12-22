// Migration 61 (visum#433): the wake-ups of each client key. `wake_subscription` holds what a key is woken for, one row
// per account, space, topic (value: its id) or wake-up reason (value: the stored reason). `client_key_wake` holds the
// program run for its wake-ups. `reveil.client_key_id` says whose a wake-up is: NULL is the main path, so the wake-ups
// already there and an install with no subscription keep working as they did.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(61, migrate61WakeSubscription) }

const sqlWakeSubscription = `CREATE TABLE wake_subscription (
  client_key_id INTEGER NOT NULL REFERENCES client_key(id),
  axis TEXT NOT NULL CHECK (axis IN ('account','space','topic','reason')),
  value TEXT NOT NULL CHECK (value<>''),
  PRIMARY KEY (client_key_id, axis, value)
)`

const sqlClientKeyWake = `CREATE TABLE client_key_wake (
  client_key_id INTEGER PRIMARY KEY REFERENCES client_key(id),
  command TEXT NOT NULL CHECK (command<>''),
  detach INTEGER NOT NULL DEFAULT 0 CHECK (detach IN (0,1))
)`

// migrate61WakeSubscription adds what is missing of the three, so a second run changes nothing.
func migrate61WakeSubscription(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	for _, step := range []migration{
		createOnce("wake_subscription", sqlWakeSubscription),
		createOnce("client_key_wake", sqlClientKeyWake),
		addColumn("reveil", "client_key_id",
			"ALTER TABLE reveil ADD COLUMN client_key_id INTEGER REFERENCES client_key(id)"),
	} {
		if err := step(ctx, c, env); err != nil {
			return err
		}
	}
	return nil
}
