// The facts of core.BrakeRefusal, read inside the transaction that reserves an automatic send: suspending, revoking a
// key or a mandate is itself a write, so it lands before the reservation or after it, never in between.

package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// brakeOnConn refuses the reservation of an automatic send the owner has stopped since its facts were read.
func (d *DB) brakeOnConn(ctx context.Context, c *sql.Conn, mandateID *int64, inactiveKey, now string,
	tr *core.Translator) error {
	facts := core.BrakeFacts{MandateID: mandateID, InactiveKey: inactiveKey, Now: now}
	var err error
	if facts.Suspension, err = d.autoSuspensionOnConn(ctx, c); err != nil {
		return err
	}
	if d.keyCaller.ID != 0 {
		_, err = activeClientKeyOnConn(ctx, c, d.keyCaller.ID)
		facts.KeyRevoked = errors.Is(err, ErrClientKeyRevoked) || errors.Is(err, sql.ErrNoRows)
		if err != nil && !facts.KeyRevoked {
			return err
		}
	}
	if mandateID != nil {
		row, err := d.mandateOnConn(ctx, c, *mandateID)
		if err != nil {
			return err
		}
		facts.Mandate = mandateEvidenceFrom(row)
	}
	return core.BrakeRefusal(facts, tr)
}

// admitAutoSendOnConn is what a send on a mandate alone passes in its reservation: the brake, then the caps.
func (d *DB) admitAutoSendOnConn(ctx context.Context, c *sql.Conn, mandateID *int64, inactiveKey, now string,
	loc *time.Location, tr *core.Translator) error {
	if err := d.brakeOnConn(ctx, c, mandateID, inactiveKey, now, tr); err != nil {
		return err
	}
	return d.checkAutoSendCapReached(ctx, c, now, loc, tr)
}
