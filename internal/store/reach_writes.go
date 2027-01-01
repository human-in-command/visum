// Write guards under a client key's reach (#799): a new case holds a message in reach, a shared case is
// not closed from one space, a hidden person's phone is not attached twice. Nothing runs without a reach.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// A sealed message holds nothing back: it answers as one that does not exist, and closing the case leaves it alone.
var caseOutsideReachSQL = "SELECT m.id FROM main.message m WHERE m.dossier_id=? " +
	"AND m.id NOT IN (SELECT id FROM temp.message WHERE dossier_id=?) AND " + authorUnsealed("m") +
	" AND " + channelUnsealed("m.canal_id") + " LIMIT 1"

// Reads `main`: the holder may be out of reach.
const phoneOutsideReachSQL = "SELECT id FROM main.identite WHERE type='telephone' AND valeur=? AND valide_au IS NULL LIMIT 1"

// No conversation in reach would hold a case opened from no message, and its key could not read it.
func (d *DB) requireCaseSource(fromID int64) error {
	if d.reach == nil || fromID != 0 {
		return nil
	}
	return core.OutsideReachError("a case opened with this client key starts from a message in its reach: " +
		"name it with --from-message")
}

// So that the rest of the write sees the case just opened.
func (d *DB) admitCaseOnConn(ctx context.Context, c *sql.Conn, caseID int64) error {
	if d.reach == nil {
		return nil
	}
	if _, err := c.ExecContext(ctx, "INSERT INTO temp."+reachCaseTable+" (id) VALUES (?)", caseID); err != nil {
		return fmt.Errorf("bring the new case #%d in reach: %w", caseID, err)
	}
	return nil
}

// Closing a case closes its messages: those out of reach would stay open on a closed case.
func (d *DB) requireWholeCaseOnConn(ctx context.Context, c *sql.Conn, caseID int64) error {
	if d.reach == nil {
		return nil
	}
	row, err := oneRow(ctx, c, caseOutsideReachSQL, caseID, caseID)
	if err != nil {
		return err
	}
	if row != nil {
		return core.OutsideReachError(fmt.Sprintf(
			"case #%d also holds messages outside the reach of the client key: it cannot be closed with this key", caseID))
	}
	return nil
}

// The cut shows as free a number a person out of reach holds. The refusal names no one.
func (d *DB) requireFreePhoneOnConn(ctx context.Context, c *sql.Conn, number string) error {
	if d.reach == nil {
		return nil
	}
	row, err := oneRow(ctx, c, phoneOutsideReachSQL, number)
	if err != nil {
		return err
	}
	if row != nil {
		return core.OutsideReachError("this phone number already belongs to a person outside the reach of the client key")
	}
	return nil
}

// The note itself reads in full (notes are not filtered), so the refusal says why.
func (d *DB) requireNoteObjectOnConn(ctx context.Context, c *sql.Conn, noteID int64, table string, objectID int64) error {
	err := d.requireInReachOnConn(ctx, c, table, objectID)
	if errors.Is(err, ErrRowNotFound) {
		return core.OutsideReachError(fmt.Sprintf(
			"note #%d is about an object outside the reach of the client key: it cannot be removed with this key", noteID))
	}
	return err
}
