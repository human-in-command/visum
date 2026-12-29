package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func (d *DB) welcomeWakeups(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location, tr *core.Translator, result *WelcomeResult) error {
	rows, err := rowMap(ctx, c, welcomeOpenWakeupsSQL+" AND "+d.wakeupView.waiting("reveil")+" ORDER BY id")
	if err != nil {
		return err
	}
	if err := d.showWakeupsOnConn(ctx, c, rows...); err != nil {
		return err
	}
	keep, old := partitionWelcomeWakeupRows(rows, nowISO, loc)
	result.OldWakeups = old
	for _, row := range rows {
		wake := WelcomeWakeup{
			ID: mustInt(row, "id"), Cause: rowString(row, "motif"),
			AtLocal:      localPtr(rowString(row, "le"), loc),
			Acknowledged: textPtr(row, "pris_en_compte_le") != nil,
		}
		if keep[wake.ID] {
			result.OpenWakeups = append(result.OpenWakeups, wake)
		}
		detail := ""
		if text := textPtr(row, "detail"); text != nil {
			detail = *text
		}
		if signalFailed(row, result.NoWakeChannel) && textPtr(row, "pris_en_compte_le") == nil && detail != "ombre" {
			result.FailedWakeups = append(result.FailedWakeups, WelcomeFailedWakeup{
				ID: wake.ID, Cause: wake.Cause, AtLocal: wake.AtLocal,
				Show: fmt.Sprintf("`%s wakeup show %d`", tr.Prog, wake.ID),
			})
		}
	}
	return nil
}

func partitionWelcomeWakeupRows(rows []map[string]any, nowISO string, loc *time.Location) (map[int64]bool, *WelcomeOldWakeups) {
	candidates := make([]core.WelcomeWakeupCandidate, len(rows))
	for i, row := range rows {
		candidates[i] = core.WelcomeWakeupCandidate{
			ID: mustInt(row, "id"), AtUTC: rowString(row, "le"),
			AcknowledgedAt: rowString(row, "pris_en_compte_le"),
		}
	}
	now, _ := core.ParseUTC(nowISO)
	keptIDs, old := core.PartitionWelcomeWakeups(candidates, now)
	keep := make(map[int64]bool, len(keptIDs))
	for _, id := range keptIDs {
		keep[id] = true
	}
	if old == nil {
		return keep, nil
	}
	oldest := ""
	if local := localPtr(old.OldestAt, loc); local != nil {
		oldest = *local
		if len(oldest) >= 10 {
			oldest = oldest[:10]
		}
	}
	return keep, &WelcomeOldWakeups{Count: old.Count, OldestLocal: oldest}
}

// signalFailed says whether a wake-up's signal failed. With no wake channel nothing is ever signalled, so only an
// explicit refusal (notify_ok = 0) is a failure; otherwise a missing notify_ok counts as one, as it always did,
// except on a wake-up held for the next start of a detached wake command: it waits, nothing failed.
func signalFailed(row map[string]any, noWakeChannel bool) bool {
	if row["notify_ok"] == nil && (noWakeChannel || core.WakeHeld(rowString(row, "notify_detail"))) {
		return false
	}
	return mustInt(row, "notify_ok") == 0
}

func uncertainSends(ctx context.Context, c *sql.Conn, loc *time.Location) ([]UncertainSend, error) {
	rows, err := rowMap(ctx, c, welcomeUncertainSendsSQL)
	if err != nil {
		return nil, err
	}
	out := make([]UncertainSend, 0, len(rows))
	for _, row := range rows {
		out = append(out, UncertainSend{
			ID: mustInt(row, "id"), Type: rowString(row, "type"),
			AtLocal:   localPtr(rowString(row, "le"), loc),
			ChannelID: intPtr(row, "canal_id"), MessageID: intPtr(row, "message_id"),
		})
	}
	return out, nil
}

func countWhere(ctx context.Context, c *sql.Conn, query string) (int64, error) {
	var n int64
	if err := c.QueryRowContext(ctx, query).Scan(&n); err != nil {
		return 0, fmt.Errorf("count rows: %w", err)
	}
	return n, nil
}

func welcomeToHandle(pairs []TriagePair) WelcomeToHandle {
	out := WelcomeToHandle{}
	for _, pair := range pairs {
		switch pair.State.State {
		case core.StateToHandle, core.StateToValidate:
			out.Total++
			switch pair.Message.Urgency {
			case "immediate":
				out.Immediate++
			case "point":
				out.Point++
			case "aucune": //nolint:misspell // stored urgency value, shared with Python
				out.None++
			}
		case core.StateToConfirm:
			out.ToConfirm++
		case core.StateToRead:
			out.ToRead++
		case core.StateInformational:
			out.Informational++
		case core.StateHandledByOwner, core.StateHandledAuto:
			out.Handled++
		}
	}
	return out
}
