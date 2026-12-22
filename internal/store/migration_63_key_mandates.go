// Migration 63 (#797): what belongs to one client key. `mandat.client_key_id` is the key a mandate serves; the mandates
// already there name none, so they keep serving the calls without a key and the keys that govern. A key gets its own
// automatic-send caps (0 is none) and its own suspension, all off: nothing changes until the owner sets them.

package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(63, migrate63KeyMandates) }

func migrate63KeyMandates(ctx context.Context, c *sql.Conn, env *migrationEnv) error {
	for _, add := range []migration{
		addColumn("mandat", "client_key_id",
			"ALTER TABLE mandat ADD COLUMN client_key_id INTEGER REFERENCES client_key(id)"),
		addColumn("client_key", "auto_cap_hourly",
			"ALTER TABLE client_key ADD COLUMN auto_cap_hourly INTEGER NOT NULL DEFAULT 0 CHECK (auto_cap_hourly>=0)"),
		addColumn("client_key", "auto_cap_daily",
			"ALTER TABLE client_key ADD COLUMN auto_cap_daily INTEGER NOT NULL DEFAULT 0 CHECK (auto_cap_daily>=0)"),
		addColumn("client_key", "auto_suspended",
			"ALTER TABLE client_key ADD COLUMN auto_suspended INTEGER NOT NULL DEFAULT 0 CHECK (auto_suspended IN (0,1))"),
	} {
		if err := add(ctx, c, env); err != nil {
			return err
		}
	}
	return nil
}
