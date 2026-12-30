// Old unread messages are closed only on the owner's approval: nothing is closed by reading.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

type ReadingOldGroup struct {
	Conversation *int64
	IDs          []int64
}

func (d *DB) ReadingOldGroups(ctx context.Context) ([]ReadingOldGroup, error) {
	pairs, err := d.TriageList(ctx, TriageOptions{})
	if err != nil {
		return nil, err
	}
	var out []ReadingOldGroup
	err = d.readConn(ctx, func(c *sql.Conn) error {
		summary, err := readingSummaryOnConn(ctx, c, pairs)
		if err != nil {
			return err
		}
		out = make([]ReadingOldGroup, 0, len(summary.Old))
		for _, group := range summary.Old {
			out = append(out, ReadingOldGroup{Conversation: group.ConversationID, IDs: group.IDs})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the reading summary: %w", err)
	}
	return out, nil
}

func (d *DB) ReadingSeenClose(ctx context.Context, ids []int64, by string, paroleID int64, at string) error {
	return d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		for _, id := range ids {
			if err := d.AddStateOnConn(ctx, c, "message_statut", id, "clos", by,
				core.ReadingSeenReason, paroleID, at); err != nil {
				return err
			}
		}
		return nil
	})
}
