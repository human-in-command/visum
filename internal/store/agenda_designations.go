package store

import (
	"context"
	"database/sql"
)

func (d *DB) PersonDesignations(ctx context.Context, id int64) (slug string, names []string, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT slug, nom FROM personne WHERE id=?1 "+
			"UNION ALL SELECT NULL, alias FROM personne_alias WHERE personne_id=?1 AND "+
			d.shownElement(elementAlias, "id"), id)
		for _, row := range rows {
			slug += rowString(row, "slug")
			names = append(names, rowString(row, "nom"))
		}
		return err
	})
	return slug, names, err
}
