// The checkpoint a wake-up carries (`historique`, field `point`): the one it was made for, or the one that joined it
// while it was open (visum#924).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// wakeupCheckpointOnConn is the latest checkpoint of a wake-up and when it came, "" for none.
func wakeupCheckpointOnConn(ctx context.Context, c *sql.Conn, wakeupID int64) (point, at string, err error) {
	row, err := oneRow(ctx, c, "SELECT apres, le FROM historique WHERE table_nom='reveil' AND ligne_id=? "+
		"AND champ='point' ORDER BY id DESC LIMIT 1", wakeupID)
	if err != nil || row == nil {
		return "", "", err
	}
	return rowString(row, "apres"), rowString(row, "le"), nil
}

// joinedCheckpointStillOpen is the checkpoint that joined a wake-up of another reason and that the caller has not
// closed since, "" for none: closing such a wake-up does not close it.
func (d *DB) joinedCheckpointStillOpen(ctx context.Context, wakeup WakeupRow) (string, error) {
	if wakeup.Reason == core.WakeupCheckpoint || d.reach != nil && !showsCheckpoint(wakeup) {
		return "", nil
	}
	var open string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		point, at, err := wakeupCheckpointOnConn(ctx, c, wakeup.ID)
		if err != nil || point == "" {
			return err
		}
		cursor, err := d.callerCursorOnConn(ctx, c)
		if err == nil && (cursor.previous == nil || *cursor.previous < at) {
			open = point
		}
		return err
	})
	return open, err
}

// showsCheckpoint says whether the detail the caller reads names a checkpoint: a limited key is shown its own only.
func showsCheckpoint(wakeup WakeupRow) bool {
	detail := textValue(wakeup.Detail)
	return core.WithoutCheckpointDetail(detail) != detail
}
