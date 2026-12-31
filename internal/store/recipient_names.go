//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
)

func (d *DB) ShownPersonName(ctx context.Context, id int64) (string, error) {
	return d.shownName(ctx, "SELECT nom FROM personne WHERE id=? AND scelle_le IS NULL", id)
}

func (d *DB) ShownNameOfAddress(ctx context.Context, address string) (string, error) {
	return d.shownName(ctx, "SELECT pe.nom FROM identite i JOIN personne pe ON pe.id=i.personne_id "+
		"WHERE i.type='mail' AND lower(i.valeur)=? AND i.valide_au IS NULL AND pe.archive_le IS NULL "+
		"AND pe.scelle_le IS NULL AND "+d.shownElement(elementIdentity, "i.id")+" ORDER BY i.id LIMIT 1", address)
}

func (d *DB) shownName(ctx context.Context, query string, arg any) (string, error) {
	var name string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, query, arg)
		if row != nil {
			name = rowString(row, "nom")
		}
		return err
	})
	return name, err
}
