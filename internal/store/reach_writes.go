// The writes over the owner's memory under a client key's reach (#799). They go through the helpers of depot_ops.go,
// which name `main` for a row read through the cut; this file holds the rules a write needs besides: a new case must
// hold a message in reach, a case shared with another space is not closed from one of them, and a phone number held by
// a person out of reach is not attached twice. Nothing here runs for a key without a reach.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// caseOutsideReachSQL finds a message of a case that the cut hides.
const caseOutsideReachSQL = "SELECT m.id FROM main.message m WHERE m.dossier_id=? " +
	"AND m.id NOT IN (SELECT id FROM temp.message WHERE dossier_id=?) LIMIT 1"

// phoneOutsideReachSQL finds the current holder of a phone number in the whole database.
const phoneOutsideReachSQL = "SELECT id FROM main.identite WHERE type='telephone' AND valeur=? AND valide_au IS NULL LIMIT 1"

// requireCaseSource refuses, under a reach, a case opened from no message: no conversation in reach would hold it, and
// the key that opened it could not read it.
func (d *DB) requireCaseSource(fromID int64) error {
	if d.reach == nil || fromID != 0 {
		return nil
	}
	return core.OutsideReachError("a case opened with this client key starts from a message in its reach: " +
		"name it with --from-message")
}

// admitCaseOnConn adds to the cut the case just opened from a message in reach, so the rest of the write sees it.
func (d *DB) admitCaseOnConn(ctx context.Context, c *sql.Conn, caseID int64) error {
	if d.reach == nil || !d.reachMemory {
		return nil
	}
	if _, err := c.ExecContext(ctx, "INSERT INTO temp."+reachCaseTable+" (id) VALUES (?)", caseID); err != nil {
		return fmt.Errorf("bring the new case #%d in reach: %w", caseID, err)
	}
	return nil
}

// requireWholeCaseOnConn refuses, under a reach, to close a case that also holds messages out of it: closing one closes
// its messages, and those would stay open on a closed case.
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

// requireFreePhoneOnConn refuses, under a reach, a phone number the cut shows as free while a person out of reach holds
// it. The refusal names no one.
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

// requireNoteObjectOnConn refuses, under a reach, to remove a note whose object is out of it. The note itself reads in
// full (notes are not filtered), so the refusal says why.
func (d *DB) requireNoteObjectOnConn(ctx context.Context, c *sql.Conn, noteID int64, table string, objectID int64) error {
	err := d.requireInReachOnConn(ctx, c, table, objectID)
	if errors.Is(err, ErrRowNotFound) {
		return core.OutsideReachError(fmt.Sprintf(
			"note #%d is about an object outside the reach of the client key: it cannot be removed with this key", noteID))
	}
	return err
}
