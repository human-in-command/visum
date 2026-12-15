// The store side of the self-cutting lists (ported from `signaler` of `assistant/coupure.py`): it
// counts the rows a listing query would show, hands the numbers to the pure core, and warns through the
// caller's channel when the reader gets only part of the list. Strictly a read.

package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// ListCutoff answers the truncation summary of a listing that showed shown rows out of the FROM and
// WHERE parts of its query (no ORDER, no LIMIT), and calls warn with the notice line when the list is
// cut. Warn may be nil: the summary still answers the true total.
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
