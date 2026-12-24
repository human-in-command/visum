// The wake-up subscriptions of the client keys (visum#433): the rows of `wake_subscription` (migration 61), one per
// target a key subscribed to, their change by the owner, and the return of a key's open wake-ups to the main path when
// it no longer receives any (revoked, or its last subscription removed), so that nothing it held is lost. What a
// subscription wakes is decided by the pure core (core.RouteWakeups).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// WakeSubscriptionRow is one subscription of a key as the answers show it: Name is the slug of the account, space or
// topic (its id when the row is gone), or the stored reason.
type WakeSubscriptionRow struct {
	core.WakeupSubscription
	Name string
}

// SubscriptionChange is what a change of a key's subscriptions came to: the rows it added or removed, and how many
// open wake-ups went back to the main path.
type SubscriptionChange struct {
	Key      ClientKeyRecord
	Changed  []core.WakeupSubscription
	Returned int64
	Shared   *CheckpointReturn // the shared checkpoint moved back with the cursor of the key
}

// WakeSubscriptions answers the subscriptions of every key, keyed by key id, with the names the listing shows.
func (d *DB) WakeSubscriptions(ctx context.Context) (map[int64][]WakeSubscriptionRow, error) {
	out := map[int64][]WakeSubscriptionRow{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT w.client_key_id, w.axis, w.value, COALESCE(CASE w.axis "+
			"WHEN 'account' THEN (SELECT slug FROM main.compte WHERE id=CAST(w.value AS INTEGER)) "+
			"WHEN 'space' THEN (SELECT slug FROM main.espace WHERE id=CAST(w.value AS INTEGER)) "+
			"WHEN 'topic' THEN (SELECT slug FROM main.sujet WHERE id=CAST(w.value AS INTEGER)) END, w.value) AS name "+
			"FROM main.wake_subscription w ORDER BY w.client_key_id, w.axis, name")
		if err != nil {
			return err
		}
		for _, row := range rows {
			key := mustInt(row, "client_key_id")
			if s, ok := core.SubscriptionOf(key, rowString(row, "axis"), rowString(row, "value")); ok {
				out[key] = append(out[key], WakeSubscriptionRow{WakeupSubscription: s, Name: rowString(row, "name")})
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the wake-up subscriptions: %w", err)
	}
	return out, nil
}

// wakeSubscriptionsOnConn reads the subscriptions of one key, or of every key when keyID is 0.
func wakeSubscriptionsOnConn(ctx context.Context, c *sql.Conn, keyID int64) ([]core.WakeupSubscription, error) {
	rows, err := rowMap(ctx, c, "SELECT client_key_id, axis, value FROM main.wake_subscription "+
		"WHERE ?=0 OR client_key_id=? ORDER BY client_key_id, axis, value", keyID, keyID)
	if err != nil {
		return nil, fmt.Errorf("read the wake-up subscriptions: %w", err)
	}
	var out []core.WakeupSubscription
	for _, row := range rows {
		if s, ok := core.SubscriptionOf(mustInt(row, "client_key_id"), rowString(row, "axis"), rowString(row, "value")); ok {
			out = append(out, s)
		}
	}
	return out, nil
}

// SubscribeClientKey adds subscriptions to an active key. sql.ErrNoRows when the key does not exist,
// ErrClientKeyRevoked when it is revoked.
func (d *DB) SubscribeClientKey(ctx context.Context, keyID int64, asked []core.WakeupSubscription,
	actor string) (SubscriptionChange, error) {
	var out SubscriptionChange
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		if out.Key, err = activeClientKeyOnConn(ctx, c, keyID); err != nil {
			return err
		}
		have, err := wakeSubscriptionsOnConn(ctx, c, keyID)
		if err != nil {
			return err
		}
		var all []core.WakeupSubscription
		all, out.Changed = core.AddSubscriptions(have, asked)
		for _, s := range out.Changed {
			if _, err := c.ExecContext(ctx, "INSERT INTO main.wake_subscription (client_key_id, axis, value) VALUES (?,?,?)",
				keyID, s.Axis, s.Value()); err != nil {
				return fmt.Errorf("subscribe the client key #%d: %w", keyID, err)
			}
		}
		if subscribesCheckpoint(all, keyID) {
			if err := seedCheckpointCursorOnConn(ctx, c, keyID); err != nil {
				return err
			}
		}
		return d.journalSubscriptionsOnConn(ctx, c, out, "subscribe", actor)
	})
	if err != nil {
		return SubscriptionChange{}, err
	}
	return out, nil
}

// UnsubscribeClientKey removes subscriptions of a key, every one of them when all is set. A key left with none goes
// back to the behaviour of a key that never subscribed: its open wake-ups return to the main path.
func (d *DB) UnsubscribeClientKey(ctx context.Context, keyID int64, asked []core.WakeupSubscription, all bool,
	actor string) (SubscriptionChange, error) {
	var out SubscriptionChange
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		if out.Key, err = activeClientKeyOnConn(ctx, c, keyID); err != nil {
			return err
		}
		have, err := wakeSubscriptionsOnConn(ctx, c, keyID)
		if err != nil {
			return err
		}
		if all {
			asked = have
		}
		left, removed := core.RemoveSubscriptions(have, asked)
		out.Changed = removed
		if len(removed) == 0 {
			return nil
		}
		for _, s := range removed {
			if _, err := c.ExecContext(ctx, "DELETE FROM main.wake_subscription WHERE client_key_id=? AND axis=? AND value=?",
				keyID, s.Axis, s.Value()); err != nil {
				return fmt.Errorf("unsubscribe the client key #%d: %w", keyID, err)
			}
		}
		if len(left) == 0 {
			if out.Returned, err = returnWakeupsToMainOnConn(ctx, c, keyID); err != nil {
				return err
			}
		}
		if !subscribesCheckpoint(left, keyID) {
			if out.Shared, err = releaseCheckpointCursorOnConn(ctx, c, keyID); err != nil {
				return err
			}
		}
		return d.journalSubscriptionsOnConn(ctx, c, out, "unsubscribe", actor)
	})
	if err != nil {
		return SubscriptionChange{}, err
	}
	return out, nil
}

// dropWakeSubscriptionsOnConn ends what a revoked key received, inside the revocation: its subscriptions and its wake
// command go, its open wake-ups return to the main path, and its checkpoint cursor to
// the shared one.
func (d *DB) dropWakeSubscriptionsOnConn(ctx context.Context, c *sql.Conn, rec *ClientKeyRecord,
	actor string) (*CheckpointReturn, error) {
	have, err := wakeSubscriptionsOnConn(ctx, c, rec.ID)
	if err != nil {
		return nil, err
	}
	if _, err := c.ExecContext(ctx, "DELETE FROM main.wake_subscription WHERE client_key_id=?", rec.ID); err != nil {
		return nil, fmt.Errorf("remove the subscriptions of the client key #%d: %w", rec.ID, err)
	}
	if _, err := c.ExecContext(ctx, "DELETE FROM main.client_key_wake WHERE client_key_id=?", rec.ID); err != nil {
		return nil, fmt.Errorf("remove the wake command of the client key #%d: %w", rec.ID, err)
	}
	returned, err := returnWakeupsToMainOnConn(ctx, c, rec.ID)
	if err != nil {
		return nil, err
	}
	moved, err := releaseCheckpointCursorOnConn(ctx, c, rec.ID)
	if err != nil {
		return nil, err
	}
	rec.Returned = returned
	return moved, d.journalSubscriptionsOnConn(ctx, c, SubscriptionChange{Key: *rec, Changed: have, Returned: returned},
		"unsubscribe", actor)
}

// returnWakeupsToMainOnConn gives the wake-ups a key has not closed back to the main path. One nobody took yet is
// marked as never announced: the main path was not told of it, and the next pass tells it.
func returnWakeupsToMainOnConn(ctx context.Context, c *sql.Conn, keyID int64) (int64, error) {
	res, err := c.ExecContext(ctx, "UPDATE main.reveil SET client_key_id=NULL, "+
		"notify_ok=CASE WHEN pris_en_compte_le IS NULL THEN NULL ELSE notify_ok END, "+
		"notify_detail=CASE WHEN pris_en_compte_le IS NULL THEN NULL ELSE notify_detail END "+
		"WHERE client_key_id=? AND suite IS NULL", keyID)
	if err != nil {
		return 0, fmt.Errorf("return the wake-ups of the client key #%d: %w", keyID, err)
	}
	returned, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count the returned wake-ups of the client key #%d: %w", keyID, err)
	}
	return returned, nil
}

// journalSubscriptionsOnConn writes the journal line of a change, nothing when it changed nothing.
func (d *DB) journalSubscriptionsOnConn(ctx context.Context, c *sql.Conn, change SubscriptionChange, field,
	actor string) error {
	if len(change.Changed) == 0 && change.Returned == 0 {
		return nil
	}
	parts := make([]string, len(change.Changed))
	for i, s := range change.Changed {
		parts[i] = s.Axis + ":" + s.Value()
	}
	return d.historizeOnConn(ctx, c, "client_key", change.Key.ID, field, nil,
		fmt.Sprintf("label=%q prefix=%s targets=[%s] wakeups_returned=%d", change.Key.Label, change.Key.Prefix,
			strings.Join(parts, ","), change.Returned), actor, 0)
}
