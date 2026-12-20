// The reading-seen write (ported from `cmd_lecture_vus` of `assistant/services_lecture.py`, issue
// #453): the plan of the old unread messages of the reading summary, and their bulk closure on the
// owner's approval, reason `seen_per_owner`, in one transaction. The pure rules are the core's
// (`core.GroupReading`, `core.SummarizeReading`); nothing is closed by reading.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// ReadingOldGroup is one old unread group of the reading summary: its conversation and the ids of
// its `to_read` messages.
type ReadingOldGroup struct {
	Conversation *int64
	IDs          []int64
}

// ReadingOldGroups lists the old unread groups of the reading summary (`synthese`): the to-read
// groups shown at two checkpoints without a signal. Strictly read-only.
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

// ReadingSeenClose closes the given old unread messages on the owner's approval, reason
// `seen_per_owner` (`cmd_lecture_vus`): one transaction, one `message_statut` line per message.
func (d *DB) ReadingSeenClose(ctx context.Context, ids []int64, by string, paroleID int64, at string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, id := range ids {
			if err := d.AddStateOnConn(ctx, c, "message_statut", id, "clos", by,
				core.ReadingSeenReason, paroleID, at); err != nil {
				return err
			}
		}
		return nil
	})
}
