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
	CursorBefore  *string // UTC ISO of `point_precedent` before closing, nil when absent
	CursorAfter   string  // UTC ISO of `point_precedent` after closing
	ReportedSends []int64
}

// closeReportsSQL reads the automatic sends a checkpoint close may mark as reported, with their creator. Pure SQL text.
func closeReportsSQL() string {
	return `
		SELECT e.id, e.client_key_id
		FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id
		WHERE e.mode='auto' AND e.simule=0 AND e.type='message' AND COALESCE(c.type,'')<>'notes' AND NOT EXISTS
		  (SELECT 1 FROM lien l WHERE l.objet_table='envoi' AND l.objet_id=e.id AND l.type='compte_rendu')
		ORDER BY e.id`
}

// reportedAtClose is the sends a close marks: the caller's own, every one to who governs (ownDeliveries).
func (d *DB) reportedAtClose(rows []map[string]any) []int64 {
	ids := []int64{}
	for _, row := range d.ownDeliveries(rows) {
		ids = append(ids, mustInt(row, "id"))
	}
	return ids
}

// CloseCheckpoint advances the `point_precedent` cursor to `now` and marks the unreported automatic
// sends of the caller (reportedAtClose) as reported (`bridge`/`compte_rendu`/`quotidien`). No-op when `point_clos` already matches
// `core.CheckpointKey(point, at, loc)`.
func (d *DB) CloseCheckpoint(ctx context.Context, point string, at, now time.Time, loc *time.Location) (CloseCheckpointResult, error) {
	key := core.CheckpointKey(point, at, loc)
	curClosed, found, err := d.GetCursor(ctx, "assistant", "point_clos", 0)
	if err != nil {
		return CloseCheckpointResult{}, err
	}
	if found && curClosed == key {
		return CloseCheckpointResult{
			Point:         point,
			Key:           key,
			AlreadyClosed: true,
			ReportedSends: []int64{},
		}, nil
	}

	var reported []int64
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, closeReportsSQL())
		if err != nil {
			return err
		}
		reported = d.reportedAtClose(rows)
		return nil
	})
	if err != nil {
		return CloseCheckpointResult{}, err
	}

	var beforePtr *string
	before, hasBefore, err := d.GetCursor(ctx, "assistant", "point_precedent", 0)
	if err != nil {
		return CloseCheckpointResult{}, err
	}
	if hasBefore {
		beforePtr = &before
	}

	nowISO := core.ToUTCISO(now)
	err = d.tx(ctx, func(c *sql.Conn) error {
		for _, sendID := range reported {
			if _, lerr := linkOnConn(ctx, c, "envoi", sendID, "bridge", "compte_rendu", "quotidien", ""); lerr != nil {
				return lerr
			}
		}
		if cerr := setCursorOnConn(ctx, c, "assistant", "point_precedent", nowISO, 0, nowISO); cerr != nil {
			return cerr
		}
		return setCursorOnConn(ctx, c, "assistant", "point_clos", key, 0, nowISO)
	})
	if err != nil {
		return CloseCheckpointResult{}, err
	}
	return CloseCheckpointResult{
		Point:         point,
		Key:           key,
		AlreadyClosed: false,
		CursorBefore:  beforePtr,
		CursorAfter:   nowISO,
		ReportedSends: reported,
	}, nil
}
