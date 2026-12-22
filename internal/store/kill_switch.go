// The one reader of the automatic-send kill switch in the store (#788): every command that must know whether automatic
// sends are suspended goes through it, on a fresh read or inside an open connection.

package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// AutoSuspended is the one reader of the automatic-send kill switch: true when `[reglage] auto_suspendu` is "1".
// A missing setting reads as off. Every reader goes through here or through autoSuspendedOnConn.
func (d *DB) AutoSuspended(ctx context.Context) (bool, error) {
	val, _, err := d.Setting(ctx, core.KillSwitchSetting)
	if err != nil {
		return false, err
	}
	return core.KillSwitchOn(val), nil
}

// autoSuspendedOnConn is AutoSuspended on a connection already held by a larger read.
func autoSuspendedOnConn(ctx context.Context, c *sql.Conn) (bool, error) {
	row, err := oneRow(ctx, c, "SELECT valeur FROM reglage WHERE cle=?", core.KillSwitchSetting)
	if err != nil {
		return false, err
	}
	return row != nil && core.KillSwitchOn(rowString(row, "valeur")), nil
}
