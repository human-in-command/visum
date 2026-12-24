// A claim is taken and released in one write transaction, so two takes cannot both win (#798).
// Under the reach of a key, a message outside it is not found, as a missing one.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// nil when there is none; an expired row is answered too, the core says what it still holds.
func readClaimOnConn(ctx context.Context, c *sql.Conn, messageID int64) (*core.MessageClaim, error) {
	row, err := oneRow(ctx, c, "SELECT mc.client_key_id, mc.expires_at, k.label, k.revoked_at "+
		"FROM message_claim mc LEFT JOIN main.client_key k ON k.id=mc.client_key_id WHERE mc.message_id=?", messageID)
	if err != nil || row == nil {
		return nil, err
	}
	expires, err := core.ParseUTC(rowString(row, "expires_at"))
	if err != nil {
		return nil, fmt.Errorf("read the expiry of the claim on message #%d: %w", messageID, err)
	}
	keyID, _ := mapInt(row, "client_key_id")
	return &core.MessageClaim{KeyID: keyID, Label: rowString(row, "label"), ExpiresAt: expires,
		Revoked: rowString(row, "revoked_at") != ""}, nil
}

// ErrMessageNotFound for an absent, sealed or out-of-reach message, before anything of its claim is read.
func claimOfMessageOnConn(ctx context.Context, c *sql.Conn, messageID int64) (*core.MessageClaim, error) {
	row, err := oneRow(ctx, c, readableMessageByIDSQL(), messageID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("%w: #%d", ErrMessageNotFound, messageID)
	}
	return readClaimOnConn(ctx, c, messageID)
}

// nil for none.
func claimJournal(claim *core.MessageClaim) any {
	if claim == nil {
		return nil
	}
	return fmt.Sprintf("client_key=%d expires_at=%s", claim.KeyID, core.ToUTCISO(claim.ExpiresAt))
}

// With core.ClaimHeld, the claim answered is the other caller's, unchanged.
func (d *DB) ClaimMessage(ctx context.Context, messageID int64, by core.ClaimCaller, now time.Time, minutes int,
	actor string) (core.MessageClaim, core.ClaimOutcome, error) {
	var next core.MessageClaim
	var outcome core.ClaimOutcome
	err := d.tx(ctx, func(c *sql.Conn) error {
		current, err := claimOfMessageOnConn(ctx, c, messageID)
		if err != nil {
			return err
		}
		next, outcome = core.TakeMessageClaim(current, by, now, minutes)
		if outcome == core.ClaimHeld {
			return nil
		}
		// Under a reach the table is a view: the write names main, the message having just been read through the cut.
		taken := core.ToUTCISO(now)
		if _, err := c.ExecContext(ctx, "INSERT INTO "+d.writeTarget("message_claim")+
			" (message_id, client_key_id, taken_at, expires_at) VALUES (?,?,?,?) "+
			"ON CONFLICT(message_id) DO UPDATE SET client_key_id=excluded.client_key_id, "+
			"taken_at=CASE WHEN ? THEN taken_at ELSE excluded.taken_at END, expires_at=excluded.expires_at",
			messageID, nullInt64(by.KeyID), taken, core.ToUTCISO(next.ExpiresAt),
			outcome == core.ClaimExtended); err != nil {
			return fmt.Errorf("claim the message #%d: %w", messageID, err)
		}
		if err := d.historizeOnConn(ctx, c, "message_claim", messageID, "claim", claimJournal(current),
			claimJournal(&next), actor, 0); err != nil {
			return err
		}
		stored, err := readClaimOnConn(ctx, c, messageID)
		if err != nil {
			return err
		}
		next = *stored
		return nil
	})
	return next, outcome, err
}

// With core.ClaimReleaseRefused, the claim answered is the one that stays.
func (d *DB) ReleaseMessage(ctx context.Context, messageID int64, by core.ClaimCaller, now time.Time,
	actor string) (*core.MessageClaim, core.ReleaseOutcome, error) {
	var current *core.MessageClaim
	var outcome core.ReleaseOutcome
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		if current, err = claimOfMessageOnConn(ctx, c, messageID); err != nil {
			return err
		}
		if outcome = core.ReleaseMessageClaim(current, by, now); outcome != core.ClaimReleased {
			return nil
		}
		if _, err := c.ExecContext(ctx, "DELETE FROM "+d.writeTarget("message_claim")+" WHERE message_id=?",
			messageID); err != nil {
			return fmt.Errorf("release the message #%d: %w", messageID, err)
		}
		return d.historizeOnConn(ctx, c, "message_claim", messageID, "claim", claimJournal(current), nil, actor, 0)
	})
	return current, outcome, err
}

// Expired rows included. An absent, sealed or out-of-reach message gives none.
func (d *DB) ClaimsOn(ctx context.Context, messageIDs []int64) ([]core.ClaimOn, error) {
	var claims []core.ClaimOn
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for _, id := range messageIDs {
			claim, err := claimOfMessageOnConn(ctx, c, id)
			if errors.Is(err, ErrMessageNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if claim != nil {
				claims = append(claims, core.ClaimOn{MessageID: id, Claim: *claim})
			}
		}
		return nil
	})
	return claims, err
}

func (t ProposeTarget) AnsweredIDs() []int64 {
	ids := []int64{t.RequestedID}
	if id := t.TargetID(); id != t.RequestedID {
		ids = append(ids, id)
	}
	for _, m := range t.Precedents {
		if openStatus(rowString(m, "statut")) {
			ids = append(ids, mustInt(m, "id"))
		}
	}
	return ids
}
