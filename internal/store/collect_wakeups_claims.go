// The claims of a pass (visum#928): which conversations each key woken for checkpoints counts, read for the pure core,
// and the conversations another agent takes, told to the reader of a checkpoint.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

// claimsOnConn are the conversations each key woken for checkpoints claims, none with no such key.
func (p wakeupPathSet) claimsOnConn(ctx context.Context, c *sql.Conn) (map[int64]map[int64]bool, error) {
	if !slices.ContainsFunc(p.keys, func(k core.WakeupKey) bool { return subscribesCheckpoint(p.subscriptions, k.ID) }) {
		return nil, nil
	}
	rows, err := rowMap(ctx, c, "SELECT DISTINCT m.canal_id, COALESCE(m.sujet_id, d.sujet_id) AS sujet_id "+
		"FROM main.message m LEFT JOIN main.dossier d ON d.id=m.dossier_id "+
		"WHERE m.statut NOT IN ('clos','ignore','envoye') AND COALESCE(m.sujet_id, d.sujet_id) IS NOT NULL")
	if err != nil {
		return nil, fmt.Errorf("read the topics of the conversations: %w", err)
	}
	topics := map[int64][]int64{}
	for _, row := range rows {
		id := mustInt(row, "canal_id")
		topics[id] = append(topics[id], mustInt(row, "sujet_id"))
	}
	rows, err = rowMap(ctx, c, "SELECT c.id, c.compte_id, COALESCE(c.espace_id, a.espace_id) AS espace_id "+
		"FROM main.canal c LEFT JOIN main.compte a ON a.id=c.compte_id")
	if err != nil {
		return nil, fmt.Errorf("read the accounts of the conversations: %w", err)
	}
	channels := make([]core.ClaimChannel, len(rows))
	for i, row := range rows {
		id := mustInt(row, "id")
		channels[i] = core.ClaimChannel{ID: id, AccountID: intPtr(row, "compte_id"), SpaceID: intPtr(row, "espace_id"),
			TopicIDs: topics[id]}
	}
	return core.CheckpointClaims(p.keys, p.subscriptions, channels), nil
}

// keptByClaims keeps what the path of keyID counts, nil with no claim at all: everything. What has no conversation is
// counted.
func keptByClaims(keyID int64, claims map[int64]map[int64]bool) func(*int64) bool {
	if len(claims) == 0 {
		return nil
	}
	return func(channel *int64) bool { return channel == nil || core.CountsAtCheckpoint(keyID, *channel, claims) }
}

// countsOfKeyOnConn is what a key with no reach counts at point.
func countsOfKeyOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, point string,
	keyID int64) (*core.PointCounts, error) {
	claims, err := in.Paths.claimsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	window, err := checkpointWindowOnConn(ctx, c, in, in.Family, point)
	if err != nil {
		return nil, err
	}
	backlog, readingIDs, err := pointBacklogOnConn(ctx, c, keyID, in, point, keptByClaims(keyID, claims), nil, window)
	if err != nil {
		return nil, err
	}
	return &core.PointCounts{Backlog: backlog, ReadingIDs: readingIDs}, nil
}

// takenByOnConn names, for a call with no reach, the other agents that count each conversation at their checkpoint and
// that the call does not claim itself.
func (d *DB) takenByOnConn(ctx context.Context, c *sql.Conn) (map[int64][]string, error) {
	paths, err := wakeupPathsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	claims, err := paths.claimsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	taken := map[int64][]string{}
	for _, key := range paths.keys {
		if key.ID == d.keyCaller.ID {
			continue
		}
		for channel := range claims[key.ID] {
			if !claims[d.keyCaller.ID][channel] {
				taken[channel] = append(taken[channel], key.Label)
			}
		}
	}
	return taken, nil
}

// markTakenBy marks the conversations of a checkpoint that other agents take; nothing is left out.
func (d *DB) markTakenBy(ctx context.Context, sections map[string][]ToHandleConversation) error {
	if d.reach != nil { // a key with a reach is told nothing of the others
		return nil
	}
	return d.readConn(ctx, func(c *sql.Conn) error {
		taken, err := d.takenByOnConn(ctx, c)
		for _, list := range sections {
			for i := range list {
				if id := list[i].Conversation; id != nil {
					list[i].TakenBy = taken[*id]
				}
			}
		}
		return err
	})
}
