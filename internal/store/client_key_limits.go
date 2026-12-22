// The limits of one client key (#797): its own automatic-send caps and its own suspension, written by the owner's
// commands and read by the guards of its sends (auto_send_cap.go, kill_switch.go). A write touches the named key alone
// and is journaled with the approval behind it.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// ErrKeyCapsNeedApproval refuses a change that raises or removes a cap of a key without the owner's approval.
var ErrKeyCapsNeedApproval = errors.New("raising or removing a cap of a client key needs the owner's approval")

// clientKeyCaps reads the caps of a row of client_key.
func clientKeyCaps(row map[string]any) core.AutoSendCaps {
	return core.AutoSendCaps{Hourly: int(mustInt(row, "auto_cap_hourly")), Daily: int(mustInt(row, "auto_cap_daily"))}
}

// activeClientKeyOnConn reads one active key: sql.ErrNoRows when the id matches none, ErrClientKeyRevoked for a
// revoked one.
func activeClientKeyOnConn(ctx context.Context, c *sql.Conn, id int64) (ClientKeyRecord, error) {
	row, err := oneRow(ctx, c, "SELECT "+clientKeyColumns+" FROM main.client_key WHERE id=?", id)
	if err != nil {
		return ClientKeyRecord{}, err
	}
	if row == nil {
		return ClientKeyRecord{}, sql.ErrNoRows
	}
	rec := clientKeyFromRow(row)
	if rec.RevokedAt != nil {
		return ClientKeyRecord{}, ErrClientKeyRevoked
	}
	return rec, nil
}

// clientKeyLabelOnConn is the label of a key, revoked or not, nil when the id matches none.
func clientKeyLabelOnConn(ctx context.Context, c *sql.Conn, id int64) (*string, error) {
	row, err := oneRow(ctx, c, "SELECT label FROM client_key WHERE id=?", id)
	if err != nil || row == nil {
		return nil, err
	}
	return textPtr(row, "label"), nil
}

// ActiveClientKey is activeClientKeyOnConn on a read of its own.
func (d *DB) ActiveClientKey(ctx context.Context, id int64) (ClientKeyRecord, error) {
	var rec ClientKeyRecord
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		rec, err = activeClientKeyOnConn(ctx, c, id)
		return err
	})
	return rec, err
}

// SetClientKeyCaps sets both caps of one active key. approvalID is the owner's approval, 0 without one: a change that
// raises or removes a cap is then refused, on the caps read in the same transaction.
func (d *DB) SetClientKeyCaps(ctx context.Context, id int64, caps core.AutoSendCaps, actor string,
	approvalID int64) (ClientKeyRecord, bool, error) {
	return d.updateClientKey(ctx, id, actor, approvalID, func(rec *ClientKeyRecord) ([]Field, error) {
		if approvalID == 0 && core.KeyCapsRequireApproval(rec.Caps, caps) {
			return nil, ErrKeyCapsNeedApproval
		}
		rec.Caps = caps
		return []Field{{Name: "auto_cap_hourly", Value: int64(caps.Hourly)},
			{Name: "auto_cap_daily", Value: int64(caps.Daily)}}, nil
	})
}

// SetClientKeySuspended suspends or resumes the automatic sends of one active key. The global switch does not move.
func (d *DB) SetClientKeySuspended(ctx context.Context, id int64, suspended bool, actor string,
	approvalID int64) (ClientKeyRecord, bool, error) {
	return d.updateClientKey(ctx, id, actor, approvalID, func(rec *ClientKeyRecord) ([]Field, error) {
		rec.Suspended = suspended
		value := int64(0)
		if suspended {
			value = 1
		}
		return []Field{{Name: "auto_suspended", Value: value}}, nil
	})
}

// updateClientKey writes the fields change gives for one active key, journaled. changed says whether one moved.
func (d *DB) updateClientKey(ctx context.Context, id int64, actor string, approvalID int64,
	change func(*ClientKeyRecord) ([]Field, error)) (rec ClientKeyRecord, changed bool, err error) {
	err = d.tx(ctx, func(c *sql.Conn) error {
		if rec, err = activeClientKeyOnConn(ctx, c, id); err != nil {
			return err
		}
		values, err := change(&rec)
		if err != nil {
			return err
		}
		moved, err := d.updateTracedOnConn(ctx, c, "client_key", id, actor, approvalID, values...)
		changed = len(moved) > 0
		return err
	})
	if err != nil {
		return ClientKeyRecord{}, false, err
	}
	return rec, changed, nil
}

// CallerKeyLimits is what `state` and `welcome` show of the key that makes the call: nil without one.
type CallerKeyLimits struct {
	Key    ClientKeyRecord
	Status core.AutoSendCapStatus // the count of its own automatic sends
}

// CallerKeyLimits reads the caps of the caller's key with the count of its own sends, and its suspension.
func (d *DB) CallerKeyLimits(ctx context.Context, now time.Time) (*CallerKeyLimits, error) {
	if d.keyCaller.ID == 0 {
		return nil, nil
	}
	var out *CallerKeyLimits
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rec, err := activeClientKeyOnConn(ctx, c, d.keyCaller.ID)
		if err != nil {
			return fmt.Errorf("read the client key of the call: %w", err)
		}
		sends, err := readAutoSendsSinceOnConn(ctx, c, guardAutoSendsSQL, dayBefore(now))
		if err != nil {
			return err
		}
		out = &CallerKeyLimits{Key: rec,
			Status: core.ComputeAutoSendCapStatus(rec.Caps, core.SendTimesOfKey(sends, rec.ID), now.UTC())}
		return nil
	})
	return out, err
}
