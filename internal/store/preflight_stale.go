// A pre-flight keeps what was to know when it was opened: titles, authors, messages. One older than the latest seal
// is opened again rather than confirmed or used, and its context is not read any more.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// sealSinceOnConn is the instant of the latest seal not older than a pre-flight opened at createdAt, "" for none.
func sealSinceOnConn(ctx context.Context, c *sql.Conn, createdAt string) (string, error) {
	var since sql.NullString
	err := c.QueryRowContext(ctx, "SELECT MAX(scelle_le) FROM main.personne WHERE scelle_le >= ?", createdAt).Scan(&since)
	if err != nil {
		return "", fmt.Errorf("read the latest seal: %w", err)
	}
	return since.String, nil
}

// overSinceOnConn is the instant from which a pre-flight may not be confirmed or used, "" while it may. A used one
// stays what it is, so that it is answered "already used" and an uncertain send is taken up again. A key with a reach
// is answered as for a pre-flight that is not there, and learns nothing of when.
func (d *DB) overSinceOnConn(ctx context.Context, c *sql.Conn, createdAt, state string, sendID *int64) (string, error) {
	if state == core.PreflightStateConsumed || sendID != nil {
		return "", nil
	}
	since, err := sealSinceOnConn(ctx, c, createdAt)
	if err != nil {
		return "", err
	}
	if since != "" && d.reach != nil {
		return "", ErrPreflightNotFound
	}
	return since, nil
}
