// The gap ledger in the store (#766): a pass records the windows its connector could not read, the health wake-up of
// the pass loads those of its account that no wake-up told yet and marks them reported, and `collection state` and
// `welcome` list the recent ones not filled. The rules (completion of a gap, what is told) are in core.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// recordCollectionGapsOnConn records the gaps a pass reported. A bound the connector did not know is completed from
// lastReadAt (when the cursor of the source last moved) and the instant of the pass; a gap the ledger refuses comes
// back as a warning, never lost.
func recordCollectionGapsOnConn(ctx context.Context, c *sql.Conn, connector string, accountID *int64,
	gaps []core.CollectionGap, lastReadAt, nowISO string) ([]string, error) {
	warnings := []string{}
	for _, raw := range gaps {
		gap, ok := core.CompleteGap(raw, lastReadAt, nowISO)
		if !ok {
			warnings = append(warnings, core.InvalidGapWarning(raw))
			continue
		}
		if gap.Once {
			if err := recordOnceGapOnConn(ctx, c, connector, accountID, gap, nowISO); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := c.ExecContext(ctx,
			"INSERT INTO collection_gap (recorded_at, connector, account_id, channel, from_at, to_at, reason) "+
				"VALUES (?,?,?,?,?,?,?)",
			nowISO, connector, int64PtrOrNil(accountID), gap.Channel, nullString(gap.From), nullString(gap.To),
			gap.Reason); err != nil {
			return nil, fmt.Errorf("record a collection gap: %w", err)
		}
	}
	return warnings, nil
}

// recordOnceGapOnConn records a gap unless an open one already says the same for its channel: the same message, read
// again by a later pass, is still one gap.
func recordOnceGapOnConn(ctx context.Context, c *sql.Conn, connector string, accountID *int64, gap core.CollectionGap,
	nowISO string) error {
	if _, err := c.ExecContext(ctx,
		"INSERT INTO collection_gap (recorded_at, connector, account_id, channel, from_at, to_at, reason) "+
			"SELECT ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM collection_gap g WHERE g.filled_at IS NULL "+
			"AND g.connector=? AND g.account_id IS ? AND g.channel=? AND g.reason=?)",
		nowISO, connector, int64PtrOrNil(accountID), gap.Channel, nullString(gap.From), nullString(gap.To), gap.Reason,
		connector, int64PtrOrNil(accountID), gap.Channel, gap.Reason); err != nil {
		return fmt.Errorf("record a collection gap: %w", err)
	}
	return nil
}

// recordSetAsideGapsOnConn records the gaps a fill leaves, under the connector and account of the gap it fills. One
// still open for the same channel and window is the same mail: a window read again records it once.
func recordSetAsideGapsOnConn(ctx context.Context, c *sql.Conn, filledID int64, gaps []core.CollectionGap,
	nowISO string) error {
	for _, gap := range gaps {
		from, to := nullString(gap.From), nullString(gap.To)
		if _, err := c.ExecContext(ctx,
			"INSERT INTO collection_gap (recorded_at, connector, account_id, channel, from_at, to_at, reason) "+
				"SELECT ?, f.connector, f.account_id, ?, ?, ?, ? FROM collection_gap f WHERE f.id=? AND NOT EXISTS ("+
				"SELECT 1 FROM collection_gap g WHERE g.filled_at IS NULL AND g.connector=f.connector "+
				"AND g.account_id IS f.account_id AND g.channel=? AND g.reason=? AND g.from_at IS ? AND g.to_at IS ?)",
			nowISO, gap.Channel, from, to, gap.Reason, filledID, gap.Channel, gap.Reason, from, to); err != nil {
			return fmt.Errorf("record a gap left by a fill: %w", err)
		}
	}
	return nil
}

// recordPassGapsOnConn records the gaps of a pass before its cursors move: the time the cursor row last moved is the
// start of a gap whose connector did not know it.
func recordPassGapsOnConn(ctx context.Context, c *sql.Conn, in batchTxInput, accountID *int64,
	nowISO string) ([]string, error) {
	if in.Collection == nil || len(in.Collection.Gaps) == 0 {
		return nil, nil
	}
	_, row, err := readCursorsOnConn(ctx, c, in.System, accountIDValue(accountID))
	if err != nil {
		return nil, err
	}
	lastReadAt := ""
	if row != nil {
		lastReadAt = row.UpdatedAt
	}
	return recordCollectionGapsOnConn(ctx, c, in.System, accountID, in.Collection.Gaps, lastReadAt, nowISO)
}

// unreportedGapsOnConn is the gaps of a connector and account that no wake-up told yet, oldest first.
func unreportedGapsOnConn(ctx context.Context, c *sql.Conn, connector string, accountID *int64) ([]core.RecordedGap, error) {
	rows, err := rowMap(ctx, c,
		"SELECT g.*, cp.slug FROM collection_gap g LEFT JOIN compte cp ON cp.id=g.account_id "+
			"WHERE g.connector=? AND g.account_id IS ? AND g.reported_at IS NULL AND g.filled_at IS NULL ORDER BY g.id",
		connector, int64PtrOrNil(accountID))
	if err != nil {
		return nil, fmt.Errorf("read the gaps to tell: %w", err)
	}
	return gapsFromRows(rows), nil
}

// markGapsReportedOnConn records that a health wake-up told these gaps.
func markGapsReportedOnConn(ctx context.Context, c *sql.Conn, ids []int64, nowISO string) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, 0, len(ids)+1)
	args = append(args, nowISO)
	for _, id := range ids {
		args = append(args, id)
	}
	if _, err := c.ExecContext(ctx, "UPDATE collection_gap SET reported_at=? WHERE reported_at IS NULL AND id IN ("+
		placeHolders(len(ids))+")", args...); err != nil {
		return fmt.Errorf("mark the gaps told: %w", err)
	}
	return nil
}

// recordGapsToldOnConn follows the health wake-up that told gaps: the detail of a wake-up merged into an open one is
// added to it (the repeated warnings already did it when they were there too), a wake-up that told only gaps is marked
// as a warning so that it is not the alert of the day, and the gaps are marked reported. A shadow wake-up reaches
// nobody: it marks nothing, and the gaps wait for the next real wake-up.
func (d *DB) recordGapsToldOnConn(ctx context.Context, c *sql.Conn, plan core.RoutedWakeupPlan, lines []WakeupReportLine,
	repeated []RepeatedWarningAlert, label, family, nowISO string) error {
	if len(plan.GapsTold) == 0 || family == "ombre" {
		return nil
	}
	for _, line := range lines {
		if line.Reason != core.WakeupHealth {
			continue
		}
		if line.MergedIntoOpen && len(repeated) == 0 {
			if err := d.appendWakeupDetailOnConn(ctx, c, line.WakeupID, line.Detail); err != nil {
				return err
			}
		}
		if !plan.HealthAlerted {
			if _, err := d.insertOnConn(ctx, c, "historique", "code", 0, false,
				Field{Name: "table_nom", Value: "reveil"}, Field{Name: "ligne_id", Value: line.WakeupID},
				Field{Name: "champ", Value: "avertissement"}, Field{Name: "avant", Value: family},
				Field{Name: "apres", Value: core.GapWarningMark(label, plan.GapsTold)}, Field{Name: "par", Value: "code"},
				Field{Name: "le", Value: nowISO},
			); err != nil {
				return err
			}
		}
	}
	return markGapsReportedOnConn(ctx, c, plan.GapsTold, nowISO)
}

// RecentCollectionGaps lists the gaps not filled recorded since the last core.GapListDays days, newest first, at most
// core.GapListLimit. Strictly read-only.
func (d *DB) RecentCollectionGaps(ctx context.Context, now time.Time) ([]core.RecordedGap, error) {
	since := core.ToUTCISO(now.Add(-time.Duration(core.GapListDays) * 24 * time.Hour))
	var out []core.RecordedGap
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		out, rerr = recentGapsOnConn(ctx, c, since)
		return rerr
	})
	if err != nil {
		return nil, fmt.Errorf("read the collection gaps: %w", err)
	}
	return out, nil
}

func recentGapsOnConn(ctx context.Context, c *sql.Conn, since string) ([]core.RecordedGap, error) {
	rows, err := rowMap(ctx, c,
		"SELECT g.*, cp.slug FROM collection_gap g LEFT JOIN compte cp ON cp.id=g.account_id "+
			"WHERE g.filled_at IS NULL AND g.recorded_at>=? ORDER BY g.id DESC LIMIT ?", since, core.GapListLimit)
	if err != nil {
		return nil, err
	}
	return gapsFromRows(rows), nil
}

func gapsFromRows(rows []map[string]any) []core.RecordedGap {
	out := make([]core.RecordedGap, 0, len(rows))
	for _, r := range rows {
		out = append(out, core.RecordedGap{
			ID: mustInt(r, "id"), Connector: rowString(r, "connector"), Account: rowString(r, "slug"),
			Channel: rowString(r, "channel"), From: rowString(r, "from_at"), To: rowString(r, "to_at"),
			Reason: rowString(r, "reason"), RecordedAt: rowString(r, "recorded_at"),
			ReportedAt: rowString(r, "reported_at"), FilledAt: rowString(r, "filled_at"),
			FillAttempts: int(mustInt(r, "fill_attempts")), FillGivenUpAt: rowString(r, "fill_given_up_at"),
		})
	}
	return out
}
