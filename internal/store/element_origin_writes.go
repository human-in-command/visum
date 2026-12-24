// The origin of a written element (#930): the key with a reach, or the space the call named. With
// neither, it has no known origin unless a message proves it.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// Only for a call of a key without a reach that names a space.
func (d *DB) SetOriginSpace(spaceID int64) { d.originSpace = spaceID }

// Also marks a row found already written: what a key writes on a person stays readable by it.
func (d *DB) markOriginOnConn(ctx context.Context, c *sql.Conn, table string, id int64) error {
	if !slices.Contains(originTables, table) {
		return nil
	}
	column, value := "client_key_id", int64(0)
	switch {
	case d.reach != nil:
		value = d.reach.KeyID
	case d.originSpace != 0:
		column, value = "espace_id", d.originSpace
	}
	if value == 0 {
		return nil
	}
	if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO main.element_origine (table_nom, ligne_id, "+column+
		") VALUES (?,?,?)", table, id, value); err != nil {
		return fmt.Errorf("record the origin of %s #%d: %w", table, id, err)
	}
	if d.reach == nil {
		return nil
	}
	if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO temp."+reachElementTable+" (table_nom, id) VALUES (?,?)",
		table, id); err != nil {
		return fmt.Errorf("show the written %s #%d: %w", table, id, err)
	}
	return nil
}

// Under a reach, reads the whole table: a row the cut hides would otherwise get a second current version.
func (d *DB) elementSource(table string) string {
	if d.reach == nil || !slices.Contains(originTables, table) {
		return table
	}
	return "main." + table
}

// ErrElementHidden refuses a write over an element the key is not shown: it would replace what it does not read.
var ErrElementHidden = errors.New("the card already holds a value this key does not read")

func (d *DB) refuseHiddenOnConn(ctx context.Context, c *sql.Conn, table string, id int64) error {
	if d.reach == nil || !slices.Contains(originTables, table) {
		return nil
	}
	var shown int
	if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM temp."+reachElementTable+" WHERE table_nom=? AND id=?",
		table, id).Scan(&shown); err != nil {
		return fmt.Errorf("read whether %s #%d is shown: %w", table, id, err)
	}
	if shown == 0 {
		return ErrElementHidden
	}
	return nil
}

// markFoundOnConn records the origin of a row a write found already there. Not for a key with a reach: naming a
// value it is not shown must not show it.
func (d *DB) markFoundOnConn(ctx context.Context, c *sql.Conn, table string, id int64) error {
	if d.reach != nil {
		return nil
	}
	return d.markOriginOnConn(ctx, c, table, id)
}

func markCollectedOnConn(ctx context.Context, c *sql.Conn, personID int64, origin channelOrigin) error {
	id := origin.accountID
	if id == nil {
		return nil
	}
	if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO main.element_origine (table_nom, ligne_id, compte_id) "+
		"VALUES (?,?,?)", elementCardTypes, personID, *id); err != nil {
		return fmt.Errorf("record where the card of #%d comes from: %w", personID, err)
	}
	return nil
}

func (d *DB) refuseHiddenVersionOnConn(ctx context.Context, c *sql.Conn, table string, current map[string]any) error {
	if current == nil || table != elementFact && table != elementTrust && table != elementTopic {
		return nil
	}
	id, err := asInt64(current["id"])
	if err != nil {
		return err
	}
	return d.refuseHiddenOnConn(ctx, c, table, id)
}
