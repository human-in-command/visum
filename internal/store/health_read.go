// Read-only inputs of the collection verdict per account (`visum health`, and its block in `welcome` and `state`): the
// recent passes of each active account, grouped by connector label, and the end of its last good pass. Every method here
// only reads.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// healthStreamDepth is how many recent passes of one stream health reads: enough to count a run of failures.
const healthStreamDepth = 10

// HealthAccountRow is one active account with what its verdict is decided from.
type HealthAccountRow struct {
	ID       int64
	Slug     string
	Provider string
	Streams  []core.HealthStream
}

// HealthAccountRows lists the active accounts, in creation order, with their recent passes per connector label (newest
// first, dry-run passes left out), each stream carrying the end of its own last good pass.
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

// healthStreamsOnConn reads the last healthStreamDepth passes of every (account, connector label) stream, by account id
// (0 for the passes of no account).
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

// lastGoodPassesOnConn gives, by account id and connector label, the end of the latest finished pass that did not fail
// (its error text does not start with the failure marker). Every label is kept, the chat ones included: which of them
// decides the freshness of an account is the core's rule, not the query's.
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

// MaxConsecutiveFailures is the longest run of failed passes in a row among every stream of every account, counted as
// `health` counts them: a failing account between two healthy ones counts, where one count over all the passes
// interleaved would show 0.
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

// maxConsecutiveFailuresOnConn counts with the rule health applies to each stream (core.StreamFailures): `health`,
// `state` and `collection state` then say the same number of failed passes in a row.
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
