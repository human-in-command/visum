//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// Enough recent passes of one stream to count a run of failures.
const healthStreamDepth = 10

type HealthAccountRow struct {
	ID       int64
	Slug     string
	Provider string
	Streams  []core.HealthStream
}

func (d *DB) HealthAccountRows(ctx context.Context) ([]HealthAccountRow, error) {
	out := []HealthAccountRow{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		accounts, qerr := rowMap(ctx, c, "SELECT id, slug, provider FROM compte WHERE actif=1 ORDER BY id")
		if qerr != nil {
			return qerr
		}
		streams, qerr := healthStreamsOnConn(ctx, c)
		if qerr != nil {
			return qerr
		}
		good, qerr := lastGoodPassesOnConn(ctx, c)
		if qerr != nil {
			return qerr
		}
		for _, row := range accounts {
			id := rowIntValue(row, "id")
			list := streams[id]
			for i := range list {
				list[i].LastGoodAt = good[id][list[i].Label]
			}
			out = append(out, HealthAccountRow{ID: id, Slug: rowTextValue(row, "slug"),
				Provider: rowTextValue(row, "provider"), Streams: list})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the collection health of the accounts: %w", err)
	}
	return out, nil
}

// By account id, 0 for the passes of no account.
func healthStreamsOnConn(ctx context.Context, c *sql.Conn) (map[int64][]core.HealthStream, error) {
	rows, err := rowMap(ctx, c,
		"SELECT compte_id, connecteur, erreurs FROM ("+
			"SELECT id, compte_id, connecteur, erreurs, "+
			"ROW_NUMBER() OVER (PARTITION BY compte_id, connecteur ORDER BY id DESC) AS rang "+
			"FROM passe WHERE mode<>'a_sec') WHERE rang<=? ORDER BY id DESC", healthStreamDepth)
	if err != nil {
		return nil, err
	}
	index := map[int64]map[string]int{}
	out := map[int64][]core.HealthStream{}
	for _, row := range rows {
		id, label := rowIntValue(row, "compte_id"), rowTextValue(row, "connecteur")
		if index[id] == nil {
			index[id] = map[string]int{}
		}
		at, seen := index[id][label]
		if !seen {
			at = len(out[id])
			index[id][label] = at
			out[id] = append(out[id], core.HealthStream{Label: label})
		}
		out[id][at].Statuses = append(out[id][at].Statuses, rowTextValue(row, "erreurs"))
	}
	return out, nil
}

// Every label is kept, the chat ones included: which of them decides the freshness of an account is the core's
// rule, not the query's.
func lastGoodPassesOnConn(ctx context.Context, c *sql.Conn) (map[int64]map[string]string, error) {
	rows, err := rowMap(ctx, c,
		"SELECT compte_id, connecteur, MAX(fin) AS fin FROM passe WHERE mode<>'a_sec' AND compte_id IS NOT NULL AND fin IS NOT NULL "+
			"AND COALESCE(erreurs,'') NOT LIKE 'ECHEC%' GROUP BY compte_id, connecteur")
	if err != nil {
		return nil, err
	}
	out := map[int64]map[string]string{}
	for _, row := range rows {
		id := rowIntValue(row, "compte_id")
		if out[id] == nil {
			out[id] = map[string]string{}
		}
		out[id][rowTextValue(row, "connecteur")] = rowTextValue(row, "fin")
	}
	return out, nil
}

// WakeupSignalRefused says that the last wake-up signal of a path was refused (the real family only): the main path, or
// a subscribed client key, whose wake command fails on its own (visum#433).
func (d *DB) WakeupSignalRefused(ctx context.Context) (bool, error) {
	var refused bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, qerr := oneRow(ctx, c, "SELECT MIN(notify_ok) AS notify_ok FROM reveil WHERE id IN (SELECT MAX(id) FROM reveil WHERE "+
			wakeupFamilyFilter("reel")+" AND notify_ok IS NOT NULL GROUP BY CASE WHEN client_key_id IN "+
			"(SELECT client_key_id FROM main.wake_subscription) THEN client_key_id ELSE 0 END)")
		if qerr != nil {
			return qerr
		}
		refused = row != nil && row["notify_ok"] != nil && rowIntValue(row, "notify_ok") == 0
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("read the last wake-up signal: %w", err)
	}
	return refused, nil
}

// Counted per stream, as `health` does: one count over all the passes interleaved would show 0 for a failing
// account between two healthy ones.
func (d *DB) MaxConsecutiveFailures(ctx context.Context) (int, error) {
	worst := 0
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var qerr error
		worst, qerr = maxConsecutiveFailuresOnConn(ctx, c)
		return qerr
	})
	if err != nil {
		return 0, fmt.Errorf("count the failed passes in a row: %w", err)
	}
	return worst, nil
}

// The rule health applies (core.StreamFailures), so that `health`, `state` and `collection state` agree.
func maxConsecutiveFailuresOnConn(ctx context.Context, c *sql.Conn) (int, error) {
	streams, err := healthStreamsOnConn(ctx, c)
	worst := 0
	for _, list := range streams {
		for _, s := range list {
			worst = max(worst, int(core.StreamFailures(s)))
		}
	}
	return worst, err
}
