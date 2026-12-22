// The one reader of the automatic-send kill switch in the store (#788): every command that must know whether automatic
// sends are suspended goes through it, on a fresh read or inside an open connection. Two switches answer (#797): the
// global one, above every key, and the one of the key that makes the call.

package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// The two switches, read in `main`: they are guards (reach_guards.go).
const (
	guardKillSwitchSQL = "SELECT valeur FROM main.reglage WHERE cle=?"
	guardKeySwitchSQL  = "SELECT auto_suspended FROM main.client_key WHERE id=?"
)

// AutoSuspended says whether the automatic sends of the caller are suspended: by the global switch (`[reglage]
// auto_suspendu` is "1", a missing setting reading as off) or by the switch of its own key. Every reader goes through
// here or through autoSuspendedOnConn.
func (d *DB) AutoSuspended(ctx context.Context) (bool, error) {
	suspension, err := d.AutoSuspension(ctx)
	return suspension.On(), err
}

// AutoSuspension is AutoSuspended with what suspends.
func (d *DB) AutoSuspension(ctx context.Context) (core.AutoSuspension, error) {
	var suspension core.AutoSuspension
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		suspension, err = d.autoSuspensionOnConn(ctx, c)
		return err
	})
	return suspension, err
}

// autoSuspendedOnConn is AutoSuspended on a connection already held by a larger read.
func (d *DB) autoSuspendedOnConn(ctx context.Context, c *sql.Conn) (bool, error) {
	suspension, err := d.autoSuspensionOnConn(ctx, c)
	return suspension.On(), err
}

func (d *DB) autoSuspensionOnConn(ctx context.Context, c *sql.Conn) (core.AutoSuspension, error) {
	row, err := oneRow(ctx, c, guardKillSwitchSQL, core.KillSwitchSetting)
	if err != nil {
		return core.AutoSuspension{}, err
	}
	out := core.AutoSuspension{Global: row != nil && core.KillSwitchOn(rowString(row, "valeur"))} //nolint:misspell // stored column, shared with Python
	if d.keyCaller.ID == 0 {
		return out, nil
	}
	key, err := oneRow(ctx, c, guardKeySwitchSQL, d.keyCaller.ID)
	if err != nil {
		return core.AutoSuspension{}, fmt.Errorf("read the suspension of the client key #%d: %w", d.keyCaller.ID, err)
	}
	out.Key = key == nil || mustInt(key, "auto_suspended") != 0 // a key that is not there sends nothing
	return out, nil
}
