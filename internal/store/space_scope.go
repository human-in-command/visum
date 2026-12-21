// The cut `--space` makes in the local views (#646): the space, its conversations, and what of a list belongs to
// them. Read-only.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// SpaceScopeOf reads the conversations of one space.
func (d *DB) SpaceScopeOf(ctx context.Context, spaceID int64) (*core.SpaceScope, error) {
	scope := &core.SpaceScope{ID: spaceID, Channels: map[int64]bool{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT id FROM canal WHERE espace_id=?", spaceID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			scope.Channels[mustInt(row, "id")] = true
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the conversations of the space: %w", err)
	}
	return scope, nil
}

// scopedPairs keeps the messages of the space.
func scopedPairs(pairs []TriagePair, scope *core.SpaceScope) []TriagePair {
	if scope == nil {
		return pairs
	}
	kept := []TriagePair{}
	for _, pair := range pairs {
		if scope.HoldsChannel(pair.Message.ChannelID) {
			kept = append(kept, pair)
		}
	}
	return kept
}

// scopedEvents keeps the events of the space.
func scopedEvents(events []core.AgendaEvent, scope *core.SpaceScope) []core.AgendaEvent {
	if scope == nil {
		return events
	}
	kept := []core.AgendaEvent{}
	for _, event := range events {
		if scope.HoldsSpace(event.SpaceID) {
			kept = append(kept, event)
		}
	}
	return kept
}

// scopedRows keeps the rows whose column names a conversation of the space.
func scopedRows(rows []map[string]any, column string, scope *core.SpaceScope) []map[string]any {
	if scope == nil {
		return rows
	}
	kept := []map[string]any{}
	for _, row := range rows {
		if scope.HoldsChannel(intPtr(row, column)) {
			kept = append(kept, row)
		}
	}
	return kept
}

// scopedCases keeps the cases with a message in a conversation of the space.
func scopedCases(ctx context.Context, c *sql.Conn, cases []core.CaseRow, scope *core.SpaceScope) ([]core.CaseRow, error) {
	if scope == nil {
		return cases, nil
	}
	rows, err := rowMap(ctx, c, "SELECT DISTINCT dossier_id, canal_id FROM message WHERE dossier_id IS NOT NULL")
	if err != nil {
		return nil, err
	}
	held := map[int64]bool{}
	for _, row := range scopedRows(rows, "canal_id", scope) {
		held[mustInt(row, "dossier_id")] = true
	}
	kept := []core.CaseRow{}
	for _, row := range cases {
		if held[row.ID] {
			kept = append(kept, row)
		}
	}
	return kept, nil
}
