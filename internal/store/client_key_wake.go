// The wake command of a client key (visum#433), in `client_key_wake` (migration 61): the program the collection starts
// for the wake-ups of that key. Only the console writes it (core.ConsoleOnly, checked by the command); the journal says
// that it changed, never the command, which may carry a secret.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// KeyWakeCommands answers the wake command of every active key that has one, by key id.
func (d *DB) KeyWakeCommands(ctx context.Context) ([]core.KeyWakeCommand, error) {
	var out []core.KeyWakeCommand
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT w.client_key_id, w.command, w.detach FROM main.client_key_wake w "+
			"JOIN main.client_key k ON k.id=w.client_key_id WHERE k.revoked_at IS NULL ORDER BY w.client_key_id")
		for _, row := range rows {
			out = append(out, core.KeyWakeCommand{KeyID: mustInt(row, "client_key_id"),
				Command: rowString(row, "command"), Detach: rowBool(row, "detach")})
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read the wake commands of the client keys: %w", err)
	}
	return out, nil
}

// SetKeyWakeCommand writes the wake command of an active key, or removes it when command is empty. sql.ErrNoRows when
// the key does not exist, ErrClientKeyRevoked when it is revoked.
func (d *DB) SetKeyWakeCommand(ctx context.Context, wake core.KeyWakeCommand, actor string) (ClientKeyRecord, error) {
	var out ClientKeyRecord
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		if out, err = activeClientKeyOnConn(ctx, c, wake.KeyID); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, "DELETE FROM main.client_key_wake WHERE client_key_id=?", wake.KeyID); err != nil {
			return fmt.Errorf("remove the wake command of the client key #%d: %w", wake.KeyID, err)
		}
		state := "removed"
		if wake.Command != "" {
			state = fmt.Sprintf("set detach=%t", wake.Detach)
			if _, err := c.ExecContext(ctx, "INSERT INTO main.client_key_wake (client_key_id, command, detach) VALUES (?,?,?)",
				wake.KeyID, wake.Command, wake.Detach); err != nil {
				return fmt.Errorf("write the wake command of the client key #%d: %w", wake.KeyID, err)
			}
		}
		return d.historizeOnConn(ctx, c, "client_key", wake.KeyID, "wake_command", nil,
			fmt.Sprintf("label=%q prefix=%s %s", out.Label, out.Prefix, state), actor, 0)
	})
	if err != nil {
		return ClientKeyRecord{}, err
	}
	return out, nil
}

// SubscribedKeyLabel is the label of a key that has a wake-up subscription, "" for any other: the cards of the owner's
// thread name the agent only once the owner told several apart.
func (d *DB) SubscribedKeyLabel(ctx context.Context, keyID int64) (string, error) {
	label := ""
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT label FROM main.client_key WHERE id=? "+
			"AND EXISTS (SELECT 1 FROM main.wake_subscription WHERE client_key_id=main.client_key.id)", keyID)
		if err == nil && row != nil {
			label = rowString(row, "label")
		}
		return err
	})
	if err != nil {
		return "", fmt.Errorf("read the label of the client key #%d: %w", keyID, err)
	}
	return label, nil
}
