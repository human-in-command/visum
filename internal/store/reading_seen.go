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
	summary, err := d.readingSummaryOf(ctx, pairs)
	if err != nil {
		return nil, err
	}
	out := make([]ReadingOldGroup, 0, len(summary.Old))
	for _, group := range summary.Old {
		out = append(out, ReadingOldGroup{Conversation: group.ConversationID, IDs: group.IDs})
	}
	return out, nil
}

// readingSummaryOf builds the reading summary of the shared list: the channels, the known people
// and the checkpoint history the grouping and the shown counts read.
func (d *DB) readingSummaryOf(ctx context.Context, pairs []TriagePair) (core.ReadingSummary, error) {
	var summary core.ReadingSummary
	err := d.readConn(ctx, func(c *sql.Conn) error {
		knownRows, err := rowMap(ctx, c, triageKnownSQL)
		if err != nil {
			return err
		}
		known := map[int64]bool{}
		for _, row := range knownRows {
			if id, ok := mapInt(row, "id"); ok {
				known[id] = true
			}
		}
		readingPairs := make([]core.ReadingPair, 0, len(pairs))
		for _, pair := range pairs {
			readingPairs = append(readingPairs, core.ReadingPair{
				Message: core.ReadingMessage{
					ID: pair.Message.ID, ConversationID: pair.Message.ChannelID,
					ReceivedAt: textValue(pair.Message.ReceivedAt), AuthorName: textValue(pair.Message.AuthorName),
					AuthorPersonID: pair.Message.AuthorPersonID, ChannelType: textValue(pair.Message.ChannelType),
				},
				State: pair.State.State,
			})
		}
		channels, err := channelRows(ctx, c)
		if err != nil {
			return err
		}
		readingChannels := make(map[int64]core.ReadingChannel, len(channels))
		for id, channel := range channels {
			ref := ""
			if channel.Ref != nil {
				ref = *channel.Ref
			}
			readingChannels[id] = core.ReadingChannel{Title: channel.Title, Type: channel.Type, ExternalRef: ref}
		}
		histRows, err := rowMap(ctx, c,
			"SELECT id, ligne_id, apres, le FROM historique WHERE table_nom='reveil' AND champ='lecture' AND avant='reel'")
		if err != nil {
			return err
		}
		history := make([]core.ReadingHistoryRow, 0, len(histRows))
		for _, row := range histRows {
			history = append(history, core.ReadingHistoryRow{
				ID: intPtr(row, "id"), LineID: intPtr(row, "ligne_id"),
				At: rowString(row, "le"), After: rowString(row, "apres"),
			})
		}
		groups := core.GroupReading(readingPairs, readingChannels, known)
		summary = core.SummarizeReading(groups, core.ReadingShownCounts(history, groups), core.ReadingGroupsMax)
		return nil
	})
	if err != nil {
		return core.ReadingSummary{}, fmt.Errorf("read the reading summary: %w", err)
	}
	return summary, nil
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
