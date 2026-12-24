// The checkpoint cursors (visum#912): the shared one, in `curseur`, and the one of each client key subscribed to checkpoints, in
// `client_key_checkpoint` (migration 66). Which one a call takes is decided by the pure core.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// checkpointCursor is one cursor: the key that holds it (0: shared), the previous checkpoint and the last one closed.
type checkpointCursor struct {
	keyID            int64
	previous, closed *string
}

// cursorHoldersOnConn reads the keys that hold a cursor, their reach resolved now.
func cursorHoldersOnConn(ctx context.Context, c *sql.Conn) (core.CursorHolders, error) {
	rows, err := rowMap(ctx, c, "SELECT client_key_id FROM main.client_key_checkpoint")
	if err != nil {
		return nil, fmt.Errorf("read the checkpoint cursors: %w", err)
	}
	holders := core.CursorHolders{}
	for _, row := range rows {
		id := mustInt(row, "client_key_id")
		if holders[id], err = resolveClientKeyReachOnConn(ctx, c, id, false); err != nil {
			return nil, err
		}
	}
	return holders, nil
}

// checkpointCursorOnConn reads the cursor of keyID, 0 for the shared one.
func checkpointCursorOnConn(ctx context.Context, c *sql.Conn, keyID int64) (checkpointCursor, error) {
	query, args := "SELECT "+sharedCursorSQL+" LIMIT 1", []any{}
	if keyID != core.MainWakeupKey {
		query, args = "SELECT previous_at, closed FROM main.client_key_checkpoint WHERE client_key_id=?", []any{keyID}
	}
	out := checkpointCursor{keyID: keyID}
	var previous, closed sql.NullString
	if err := c.QueryRowContext(ctx, query, args...).Scan(&previous, &closed); err != nil {
		return out, fmt.Errorf("read the checkpoint cursor: %w", err)
	}
	if previous.Valid {
		out.previous = &previous.String
	}
	if closed.Valid {
		out.closed = &closed.String
	}
	return out, nil
}

// callerCursorOnConn is the cursor the call reads and moves.
func (d *DB) callerCursorOnConn(ctx context.Context, c *sql.Conn) (checkpointCursor, error) {
	holders, err := cursorHoldersOnConn(ctx, c)
	if err != nil {
		return checkpointCursor{}, err
	}
	return checkpointCursorOnConn(ctx, c, core.CheckpointCursorKey(d.keyCaller.ID, holders))
}

// HoldsCheckpointCursor says the call has a cursor of its own.
func (d *DB) HoldsCheckpointCursor(ctx context.Context) (bool, error) {
	var holds bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		cursor, err := d.callerCursorOnConn(ctx, c)
		holds = cursor.keyID != core.MainWakeupKey
		return err
	})
	return holds, err
}

// moveCheckpointCursorOnConn closes the checkpoint closedKey on the cursor of keyID, at nowISO.
func moveCheckpointCursorOnConn(ctx context.Context, c *sql.Conn, keyID int64, closedKey, nowISO string) error {
	if keyID == core.MainWakeupKey {
		if err := setCursorOnConn(ctx, c, "assistant", "point_precedent", nowISO, 0, nowISO); err != nil {
			return err
		}
		return setCursorOnConn(ctx, c, "assistant", "point_clos", closedKey, 0, nowISO)
	}
	if _, err := c.ExecContext(ctx, "UPDATE main.client_key_checkpoint SET previous_at=?, closed=? WHERE client_key_id=?",
		nowISO, closedKey, keyID); err != nil {
		return fmt.Errorf("move the checkpoint cursor of the client key #%d: %w", keyID, err)
	}
	return nil
}

// seedCheckpointCursorOnConn gives a key that subscribes to checkpoints its own cursor, starting at the shared one. A cursor it
// already holds is left as it is.
func seedCheckpointCursorOnConn(ctx context.Context, c *sql.Conn, keyID int64) error {
	if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO main.client_key_checkpoint (client_key_id, previous_at, "+
		"closed) SELECT ?, "+sharedCursorSQL, keyID); err != nil {
		return fmt.Errorf("give the client key #%d its checkpoint cursor: %w", keyID, err)
	}
	return nil
}

// CheckpointReturn is the shared checkpoint moving back when a key gives up its cursor: At is the date it goes back
// to, nil when none was closed yet.
type CheckpointReturn struct{ At *string }

// releaseCheckpointCursorOnConn ends the cursor of a key: the shared one goes back to where the key was when it was
// behind, and may then close the current checkpoint again. It says so, nil when the shared one did not move.
func releaseCheckpointCursorOnConn(ctx context.Context, c *sql.Conn, keyID int64) (*CheckpointReturn, error) {
	holders, err := cursorHoldersOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	if _, holds := holders[keyID]; !holds {
		return nil, nil
	}
	own, err := checkpointCursorOnConn(ctx, c, keyID)
	if err != nil {
		return nil, err
	}
	shared, err := checkpointCursorOnConn(ctx, c, core.MainWakeupKey)
	if err != nil {
		return nil, err
	}
	var moved *CheckpointReturn
	if previous, rewound := core.ReleasedCheckpointCursor(shared.previous, own.previous); rewound {
		moved = &CheckpointReturn{At: previous}
		if _, err := c.ExecContext(ctx, "DELETE FROM main.curseur WHERE systeme='assistant' AND compte_id=0 "+
			"AND cle IN ('point_precedent','point_clos')"); err != nil {
			return nil, fmt.Errorf("move the shared checkpoint cursor back: %w", err)
		}
		if previous != nil {
			if err := setCursorOnConn(ctx, c, "assistant", "point_precedent", *previous, 0, *previous); err != nil {
				return nil, err
			}
		}
	}
	if _, err := c.ExecContext(ctx, "DELETE FROM main.client_key_checkpoint WHERE client_key_id=?", keyID); err != nil {
		return nil, fmt.Errorf("remove the checkpoint cursor of the client key #%d: %w", keyID, err)
	}
	return moved, nil
}

// pathDeliveries keeps, of the automatic sends, those of the call's checkpoint: among the ones it may use
// (ownDeliveries), those of its cursor.
func (d *DB) pathDeliveries(rows []map[string]any, holders core.CursorHolders) []map[string]any {
	out := []map[string]any{}
	for _, row := range d.ownDeliveries(rows) {
		creator, channel := sendOwnerAndChannel(row)
		if core.OnCheckpointPath(creator, channel, d.keyCaller.ID, holders) {
			out = append(out, row)
		}
	}
	return out
}

// sendOwnerAndChannel reads the key that made a send and its conversation, 0 for none.
func sendOwnerAndChannel(row map[string]any) (int64, int64) {
	var creator, channel int64
	if id := intPtr(row, creatorKeyColumn); id != nil {
		creator = *id
	}
	if id := intPtr(row, "canal_id"); id != nil {
		channel = *id
	}
	return creator, channel
}
