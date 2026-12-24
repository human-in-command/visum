// Closing a checkpoint (ported from `clore_point` in `assistant/services_etat.py`): shared by
// `checkpoint close` and `wakeup close` of a checkpoint wake-up (#448, #449).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// CloseCheckpointResult is the outcome of closing one checkpoint (`clore_point`).
type CloseCheckpointResult struct {
	Point         string
	Key           string
	AlreadyClosed bool
	CursorBefore  *string // UTC ISO of the previous checkpoint before closing, nil when absent
	CursorAfter   string  // UTC ISO of the previous checkpoint after closing
	ReportedSends []int64
}

// closeReportsSQL reads the automatic sends a checkpoint close may mark as reported, with their creator; unsealed
// only when asked. Pure SQL text.
func closeReportsSQL(unsealedOnly bool) string {
	sealed := ""
	if unsealedOnly {
		sealed = " AND " + unsealedSendCondition("e")
	}
	return `
		SELECT e.id, e.client_key_id, e.canal_id
		FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id
		WHERE e.mode='auto' AND e.simule=0 AND e.type='message' AND COALESCE(c.type,'')<>'notes' AND NOT EXISTS
		  (SELECT 1 FROM lien l WHERE l.objet_table='envoi' AND l.objet_id=e.id AND l.type='compte_rendu')` + sealed + `
		ORDER BY e.id`
}

// reportedAtClose is the sends a close marks: those of the caller's path (pathDeliveries).
func (d *DB) reportedAtClose(rows []map[string]any, holders core.CursorHolders) []int64 {
	ids := []int64{}
	for _, row := range d.pathDeliveries(rows, holders) {
		ids = append(ids, mustInt(row, "id"))
	}
	return ids
}

// CloseCheckpoint advances the caller's checkpoint cursor to `now` and marks the unreported automatic sends of its
// path as reported (`bridge`/`compte_rendu`/`quotidien`). No-op when that cursor already closed
// `core.CheckpointKey(point, at, loc)`. Under a reach, only the sends in reach and unsealed are marked and named.
func (d *DB) CloseCheckpoint(ctx context.Context, point string, at, now time.Time, loc *time.Location) (CloseCheckpointResult, error) {
	res := CloseCheckpointResult{Point: point, Key: core.CheckpointKey(point, at, loc), ReportedSends: []int64{}}
	nowISO := core.ToUTCISO(now)
	err := d.tx(ctx, func(c *sql.Conn) error {
		cursor, err := d.callerCursorOnConn(ctx, c)
		if err != nil {
			return err
		}
		if cursor.closed != nil && *cursor.closed == res.Key {
			res.AlreadyClosed = true
			return nil
		}
		holders, err := cursorHoldersOnConn(ctx, c)
		if err != nil {
			return err
		}
		rows, err := rowMap(ctx, c, closeReportsSQL(d.reach != nil))
		if err != nil {
			return err
		}
		res.ReportedSends = d.reportedAtClose(rows, holders)
		for _, sendID := range res.ReportedSends {
			if _, err := linkOnConn(ctx, c, "envoi", sendID, "bridge", "compte_rendu", "quotidien", ""); err != nil {
				return err
			}
		}
		res.CursorBefore, res.CursorAfter = cursor.previous, nowISO
		mark := res.Key
		if cursor.closed != nil {
			mark = core.LaterCheckpointKey(*cursor.closed, res.Key)
		}
		return moveCheckpointCursorOnConn(ctx, c, cursor.keyID, mark, nowISO)
	})
	if err != nil {
		return CloseCheckpointResult{}, err
	}
	return res, nil
}
