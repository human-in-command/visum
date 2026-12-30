// A write touches the named key alone and is journaled with the approval behind it (#797).

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var ErrKeyCapsNeedApproval = errors.New("raising or removing a cap of a client key needs the owner's approval")

func clientKeyCaps(row map[string]any) core.AutoSendCaps {
	return core.AutoSendCaps{Hourly: int(mustInt(row, "auto_cap_hourly")), Daily: int(mustInt(row, "auto_cap_daily"))}
}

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

func clientKeyLabelOnConn(ctx context.Context, c *sql.Conn, id int64) (*string, error) {
	row, err := oneRow(ctx, c, "SELECT label FROM client_key WHERE id=?", id)
	if err != nil || row == nil {
		return nil, err
	}
	return textPtr(row, "label"), nil
}

func (d *DB) ActiveClientKey(ctx context.Context, id int64) (ClientKeyRecord, error) {
	var rec ClientKeyRecord
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		rec, err = activeClientKeyOnConn(ctx, c, id)
		return err
	})
	return rec, err
}

// approvalID 0 means no approval: a change that raises or removes a cap is then refused,
// on the caps read in the same transaction.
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

// The global switch does not move.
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

func (d *DB) updateClientKey(ctx context.Context, id int64, actor string, approvalID int64,
	change func(*ClientKeyRecord) ([]Field, error)) (rec ClientKeyRecord, changed bool, err error) {
	err = d.txKeeping(ctx, approvalID, func(c *sql.Conn) error {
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

// nil when the call is made without a key.
type CallerKeyLimits struct {
	Key    ClientKeyRecord
	Status core.AutoSendCapStatus
}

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
