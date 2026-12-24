package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// from holds the FROM and WHERE parts of the query, with no ORDER nor LIMIT. warn may be nil.
func (d *DB) ListCutoff(ctx context.Context, shown int, from string, args []any,
	warn func(string)) (core.TruncationInfo, error) {
	var total int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		query := "SELECT COUNT(*) FROM " + from
		if err := c.QueryRowContext(ctx, query, args...).Scan(&total); err != nil {
			return fmt.Errorf("count the listed rows: %w", err)
		}
		return nil
	})
	if err != nil {
		return core.TruncationInfo{}, err
	}
	info := core.TruncationSummary(shown, int(total))
	if info.Truncated && warn != nil {
		warn(core.TruncationNotice(shown, info))
	}
	return info, nil
}
