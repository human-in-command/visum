// What a read says of the parts of a card it is not shown (#930): nothing is asked about a value that is there, and
// a value written over a placed one stays placed.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
)

// hiddenTrustOnConn is the persons whose current trust level the call is not shown. They are not said to be still
// to qualify.
func (d *DB) hiddenTrustOnConn(ctx context.Context, c *sql.Conn) (map[int64]bool, error) {
	out := map[int64]bool{}
	if d.reach == nil {
		return out, nil
	}
	rows, err := rowMap(ctx, c, "SELECT personne_id FROM main.confiance WHERE valide_au IS NULL AND id NOT IN "+
		shownElementIDs(elementTrust))
	if err != nil {
		return nil, fmt.Errorf("read the trust levels left out: %w", err)
	}
	for _, row := range rows {
		out[mustInt(row, "personne_id")] = true
	}
	return out, nil
}

// shownColumn reads a column of the card of a person as the call is shown it: otherwise in its place.
func (d *DB) shownColumn(column, idColumn, otherwise string) string {
	if d.reach == nil {
		return column
	}
	return "CASE WHEN " + d.shownElement(elementCardTypes, idColumn) + " THEN " + column + " ELSE " + otherwise + " END"
}

// keepPlacementOnConn carries to a new version what the owner placed on the one it replaces: a space, or common to
// every agent, is said of the element and not of its value of the day.
func (d *DB) keepPlacementOnConn(ctx context.Context, c *sql.Conn, table string, replaces any, id int64) error {
	if replaces == nil || table != elementFact && table != elementTrust && table != elementTopic {
		return nil
	}
	if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO main.element_origine (table_nom, ligne_id, espace_id, commun) "+
		"SELECT table_nom, ?, espace_id, commun FROM main.element_origine WHERE table_nom=? AND ligne_id=? AND "+
		"(commun=1 OR espace_id IS NOT NULL)", id, table, replaces); err != nil {
		return fmt.Errorf("keep where %s #%d was placed: %w", table, id, err)
	}
	return d.noteCommonOnConn(ctx, c, table, id)
}

// noteCommonOnConn remembers that this call wrote a value every agent reads.
func (d *DB) noteCommonOnConn(ctx context.Context, c *sql.Conn, table string, id int64) error {
	var common int
	if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM main.element_origine WHERE table_nom=? AND ligne_id=? AND "+
		"commun=1", table, id).Scan(&common); err != nil {
		return fmt.Errorf("read whether %s #%d is common: %w", table, id, err)
	}
	d.wroteCommon = d.wroteCommon || common > 0
	return nil
}

// WroteCommon says this call wrote a new value that every agent reads.
func (d *DB) WroteCommon() bool { return d.wroteCommon }

// shownNatureOf is the nature of a person as the call is shown it, "" when it is left out.
func (d *DB) shownNatureOf(ctx context.Context, personID int64, nature string) (string, error) {
	if d.reach == nil {
		return nature, nil
	}
	shown, err := d.countsSome(ctx, "SELECT COUNT(*) FROM main.personne WHERE id="+strconv.FormatInt(personID, 10)+
		" AND "+d.shownElement(elementCardTypes, "id"))
	if err != nil || !shown {
		return "", err
	}
	return nature, nil
}

// shownCategoryOnConn is the category column of a person as this connection is shown it, for a read that has no
// DB at hand: the elements are cut on a connection of a key with a reach, and on no other.
func shownCategoryOnConn(ctx context.Context, c *sql.Conn) (string, error) {
	var cut int
	if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM temp.sqlite_master WHERE name=?", reachElementTable).
		Scan(&cut); err != nil {
		return "", fmt.Errorf("read whether the cards are cut: %w", err)
	}
	if cut == 0 {
		return "categorie", nil
	}
	return "CASE WHEN id IN " + shownElementIDs(elementCardTypes) + " THEN categorie END", nil
}
