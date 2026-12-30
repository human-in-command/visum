//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// A key with a reach reads `espace` cut, so it is told of its own spaces only.
func topicSpacesOnConn(ctx context.Context, c *sql.Conn) (map[int64][]string, error) {
	rows, err := rowMap(ctx, c, "SELECT se.sujet_id, e.slug FROM sujet_espace se JOIN espace e ON e.id=se.espace_id "+
		"ORDER BY e.slug")
	if err != nil {
		return nil, fmt.Errorf("read the spaces of the topics: %w", err)
	}
	out := map[int64][]string{}
	for _, row := range rows {
		id := mustInt(row, "sujet_id")
		out[id] = append(out[id], rowString(row, "slug"))
	}
	return out, nil
}

// No space makes the topic shared again.
func (d *DB) TopicScopeSet(ctx context.Context, topicID int64, spaceIDs []int64, by string, paroleID int64) (
	before, after []string, err error) {
	err = d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		spaces, err := topicSpacesOnConn(ctx, c)
		if err != nil {
			return err
		}
		before = spaces[topicID]
		if _, err := c.ExecContext(ctx, "DELETE FROM sujet_espace WHERE sujet_id=?", topicID); err != nil {
			return fmt.Errorf("detach the topic #%d: %w", topicID, err)
		}
		ids := slices.Clone(spaceIDs)
		slices.Sort(ids)
		for _, space := range slices.Compact(ids) {
			if _, err := c.ExecContext(ctx, "INSERT INTO sujet_espace (sujet_id, espace_id) VALUES (?,?)",
				topicID, space); err != nil {
				return fmt.Errorf("attach the topic #%d: %w", topicID, err)
			}
		}
		if spaces, err = topicSpacesOnConn(ctx, c); err != nil {
			return err
		}
		after = spaces[topicID]
		if slices.Equal(before, after) {
			return nil
		}
		return d.historizeOnConn(ctx, c, "sujet", topicID, "espaces", strings.Join(before, ","), strings.Join(after, ","),
			by, paroleID)
	})
	return before, after, err
}
