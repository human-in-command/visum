// What is new at a later checkpoint of a day (visum#926): what arrived, was sent or came due since the previous one of
// the same path, told apart by the passes recorded at each checkpoint.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// A nil window holds everything.
type checkpointWindow struct {
	sincePass, untilPass int64 // untilPass 0: no bound, the point is looked at for the first time
	sinceAt, untilAt     time.Time
}

func (w *checkpointWindow) holds(at string) bool {
	if w == nil {
		return true
	}
	t, err := core.ParseUTC(at)
	return err == nil && t.After(w.sinceAt) && (w.untilAt.IsZero() || !t.After(w.untilAt))
}

// nil at the first checkpoint of the day.
func checkpointWindowOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, family, point string) (
	*checkpointWindow, error) {
	rows, err := rowMap(ctx, c,
		"SELECT ligne_id, apres, le FROM historique WHERE table_nom='passe' AND champ='point' AND avant=? AND le>=?",
		family, core.ToUTCISO(in.NowTime.Add(-24*time.Hour)))
	if err != nil {
		return nil, fmt.Errorf("read the checkpoints of the day: %w", err)
	}
	w, previous := checkpointWindow{}, false
	for _, row := range rows {
		at, err := core.ParseUTC(rowString(row, "le"))
		if err != nil || core.LocalDay(at, in.Zone) != core.LocalDay(in.NowTime, in.Zone) {
			continue
		}
		pass := mustInt(row, "ligne_id")
		if rowString(row, "apres") != point {
			previous = true
			if pass >= w.sincePass {
				w.sincePass, w.sinceAt = pass, at
			}
		} else if w.untilPass == 0 || pass < w.untilPass {
			w.untilPass, w.untilAt = pass, at
		}
	}
	if !previous {
		return nil, nil
	}
	return &w, nil
}

func checkpointWindowNewMessagesSQL(n int) string {
	return "SELECT id FROM main.message WHERE id IN (" + placeHolders(n) + ") AND passe_id>? AND (?=0 OR passe_id<=?)"
}

func pairMessageIDs(pairs []TriagePair) []int64 {
	seen := make(map[int64]bool, len(pairs))
	ids := make([]int64, 0, len(pairs))
	for _, p := range pairs {
		if !seen[p.Message.ID] {
			seen[p.Message.ID] = true
			ids = append(ids, p.Message.ID)
		}
	}
	return ids
}

func (w *checkpointWindow) arrivedPairIDsOnConn(ctx context.Context, c *sql.Conn, pairs []TriagePair) (map[int64]bool, error) {
	arrived := map[int64]bool{}
	for _, chunk := range core.ChunkSlice(pairMessageIDs(pairs), 500) {
		args := append(int64Args(chunk), w.sincePass, w.untilPass, w.untilPass)
		rows, err := rowMap(ctx, c, checkpointWindowNewMessagesSQL(len(chunk)), args...)
		if err != nil {
			return nil, fmt.Errorf("read the new messages: %w", err)
		}
		for _, row := range rows {
			arrived[mustInt(row, "id")] = true
		}
	}
	return arrived, nil
}

func (w *checkpointWindow) newsOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, pairs []TriagePair,
	keep func(*int64) bool, total core.CheckpointBacklog) (*core.CheckpointBacklog, error) {
	if w == nil {
		return nil, nil
	}
	news := &core.CheckpointBacklog{}
	if len(pairs) > 0 {
		arrived, err := w.arrivedPairIDsOnConn(ctx, c, pairs)
		if err != nil {
			return nil, err
		}
		ofNew := slices.DeleteFunc(slices.Clone(pairs), func(p TriagePair) bool { return !arrived[p.Message.ID] })
		if len(ofNew) > 0 {
			if news.NotUrgent, err = checkpointNotUrgentCountOnConn(ctx, c, in.Family, ofNew); err != nil {
				return nil, err
			}
		}
	}
	var err error
	if news.FollowUpsDue, err = checkpointFollowUpsDueOnConn(ctx, c, in.Now, keep, w); err != nil {
		return nil, err
	}
	if news.NextSteps, err = checkpointNextStepsOnConn(ctx, c, in, keep, w); err != nil {
		return nil, err
	}
	if total.Reports == 0 {
		return news, nil
	}
	sends, err := rowMap(ctx, c, autoReportsSQL())
	if err != nil {
		return nil, fmt.Errorf("read the new sends: %w", err)
	}
	for _, row := range keptRows(sends, keep) {
		if w.holds(rowString(row, "le")) {
			news.Reports++
		}
	}
	return news, nil
}
