package store

import (
	"context"
	"database/sql"
)

// "" when the topic does not exist.
func (d *DB) TopicSlug(ctx context.Context, id int64) (string, error) {
	slug := ""
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT slug FROM sujet WHERE id=?", id)
		if err != nil || row == nil {
			return err
		}
		slug = rowString(row, "slug")
		return nil
	})
	return slug, err
}
