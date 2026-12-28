//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type CloseCheckpointResult struct {
	Point           string
	Key             string
	AlreadyClosed   bool
	SupersededBy    string
	UsedCurrentTime bool
	CursorBefore    *string // UTC ISO, nil when absent
	CursorAfter     string  // UTC ISO
	ReportedSends   []int64
}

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

func (d *DB) reportedAtClose(rows []map[string]any, holders core.CursorHolders) []int64 {
	ids := []int64{}
	for _, row := range d.pathDeliveries(rows, holders) {
		ids = append(ids, mustInt(row, "id"))
	}
	return ids
}

// No-op when the caller's cursor already closed this checkpoint key. Marks only the sends of its own path and,
// under a reach, only those in reach and unsealed.
func (d *DB) CloseCheckpoint(ctx context.Context, point string, at, now time.Time, loc *time.Location) (CloseCheckpointResult, error) {
	return d.CloseCheckpointRead(ctx, point, at, now, loc, "")
}

func (d *DB) CloseCheckpointRead(ctx context.Context, point string, at, now time.Time, loc *time.Location, readAt string) (CloseCheckpointResult, error) {
	res := CloseCheckpointResult{Point: point, Key: core.CheckpointKey(point, at, loc), ReportedSends: []int64{}}
	err := d.tx(ctx, func(c *sql.Conn) error {
		cursor, err := d.callerCursorOnConn(ctx, c)
		if err != nil {
			return err
		}
		if cursor.closed != nil && core.CheckpointKeyCovered(*cursor.closed, res.Key) {
			res.AlreadyClosed = true
			if core.LaterCheckpointKey(*cursor.closed, res.Key) != res.Key {
				res.SupersededBy = *cursor.closed
			}
			return nil
		}
		read, usedCurrent, err := core.ResolveCheckpointCloseRead(readAt, cursor.readAt, now, cursor.previous)
		if err != nil {
			return err
		}
		readISO := core.ToUTCISO(read)
		res.UsedCurrentTime = usedCurrent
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
		res.CursorBefore, res.CursorAfter = cursor.previous, readISO
		mark := res.Key
		if cursor.closed != nil {
			mark = core.LaterCheckpointKey(*cursor.closed, res.Key)
		}
		return moveCheckpointCursorOnConn(ctx, c, cursor.keyID, mark, readISO)
	})
	if err != nil {
		return CloseCheckpointResult{}, err
	}
	return res, nil
}
