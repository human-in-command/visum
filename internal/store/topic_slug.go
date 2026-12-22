// The slug of a topic read by its id, so that a fix hint can name the topic a command must set.

package store

import (
	"context"
	"database/sql"
)

// TopicSlug is the slug of a topic, "" when it does not exist.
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
