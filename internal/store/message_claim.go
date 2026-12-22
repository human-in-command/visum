// The storage of the claim on a message (#798): read with its holder's label, taken and released in one write
// transaction so that two concurrent takes cannot both win. What a take or a release does is decided by the pure
// core (core.TakeMessageClaim). Under the reach of a key, a message outside it is not found, as a missing one.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// readClaimOnConn is the claim row of a message with its holder's label, nil when there is none. An expired row is
// answered too: the core says what it still holds.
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

// claimOfMessageOnConn answers a readable message's claim; ErrMessageNotFound for an absent, sealed or
// out-of-reach message, before anything of its claim is read.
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

// claimJournal is a claim as a journal line writes it, nil for none.
func claimJournal(claim *core.MessageClaim) any {
	if claim == nil {
		return nil
	}
	return fmt.Sprintf("client_key=%d expires_at=%s", claim.KeyID, core.ToUTCISO(claim.ExpiresAt))
}

// ClaimMessage takes or extends the claim of a message for by. It answers the claim standing after the call, which
// is the other caller's, unchanged, when the outcome is core.ClaimHeld.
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

// ReleaseMessage releases the claim of a message for by. With core.ClaimReleaseRefused, the claim answered is the
// one that stays.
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

// ClaimsOn reads the claim rows of the messages a write answers, expired ones included. A message that is absent,
// sealed or out of reach gives none: the write answers for it as it always does.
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

// AnsweredIDs are the messages a proposal answers: the one asked, the one it goes to, and the earlier messages of the
// burst it closes, which are the ones still open.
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
