//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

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

func scopedCasesSQL(n int) string {
	return "SELECT DISTINCT dossier_id, canal_id FROM message WHERE dossier_id IS NOT NULL AND dossier_id IN (" +
		placeHolders(n) + ")"
}

func caseRowIDs(cases []core.CaseRow) []int64 {
	seen := make(map[int64]bool, len(cases))
	ids := make([]int64, 0, len(cases))
	for _, row := range cases {
		if !seen[row.ID] {
			seen[row.ID] = true
			ids = append(ids, row.ID)
		}
	}
	return ids
}

func scopedCases(ctx context.Context, c *sql.Conn, cases []core.CaseRow, scope *core.SpaceScope) ([]core.CaseRow, error) {
	if scope == nil {
		return cases, nil
	}
	if len(cases) == 0 {
		return []core.CaseRow{}, nil
	}
	held := map[int64]bool{}
	for _, chunk := range core.ChunkSlice(caseRowIDs(cases), 500) {
		rows, err := c.QueryContext(ctx, scopedCasesSQL(len(chunk)), int64Args(chunk)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var dossierID int64
			var channelID sql.NullInt64
			if err := rows.Scan(&dossierID, &channelID); err != nil {
				_ = rows.Close()
				return nil, err
			}
			var chPtr *int64
			if channelID.Valid {
				v := channelID.Int64
				chPtr = &v
			}
			if scope.HoldsChannel(chPtr) {
				held[dossierID] = true
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	kept := []core.CaseRow{}
	for _, row := range cases {
		if held[row.ID] {
			kept = append(kept, row)
		}
	}
	return kept, nil
}
