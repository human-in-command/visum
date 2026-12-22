// The claim on a message, checked where a pre-flight is used (#796): inside the transaction that consumes it, so that
// every write going through a pre-flight meets it, and a claim taken since the pre-flight was opened counts.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// claimant is what the check of a claim needs of the call: the hash of a key presented without being authenticated
// (open mode), the zone and the language of the refusal.
type claimant struct {
	presentedHash string
	loc           *time.Location
	tr            *core.Translator
}

// SetClaimant names who the call is for a claim, beside the authenticated key (SetCallerKey).
func (d *DB) SetClaimant(presentedHash string, loc *time.Location, tr *core.Translator) {
	d.claimant = claimant{presentedHash: presentedHash, loc: loc, tr: tr}
}

// consumedMessagesSQL reads the messages named by a pre-flight, by the send that uses it and by a proposal: those of
// the send, else the ones given.
const consumedMessagesSQL = "SELECT p.message_id AS preflight, COALESCE(e.message_id, ?) AS send, " +
	"pr.message_id AS proposal " +
	"FROM main.preflight p LEFT JOIN main.envoi e ON e.id=? " +
	"LEFT JOIN main.proposition pr ON pr.id=COALESCE(e.proposition_id, ?) WHERE p.id=?"

// requireUnclaimedOnConn refuses the use of a pre-flight when another key holds a message it answers. sendID is 0 for
// a draft, which has no send; messageID and proposalID name what it answers then.
func (d *DB) requireUnclaimedOnConn(ctx context.Context, c *sql.Conn, preflightID, sendID int64,
	messageID, proposalID *int64, now string) error {
	if d.claimant.tr == nil {
		return nil // no caller was named: the writes of the code's own
	}
	row, err := oneRow(ctx, c, consumedMessagesSQL, nullInt64Ptr(messageID), sendID, nullInt64Ptr(proposalID),
		preflightID)
	if err != nil || row == nil {
		return err
	}
	at, err := core.ParseUTC(now)
	if err != nil {
		return fmt.Errorf("read the instant of the write: %w", err)
	}
	for _, id := range core.ConsumedMessageIDs(intPtr(row, "preflight"), intPtr(row, "send"), intPtr(row, "proposal")) {
		claim, err := readClaimOnConn(ctx, c, id)
		if err != nil {
			return err
		}
		if !claim.Active(at) {
			continue
		}
		keyID, err := d.claimKeyIDOnConn(ctx, c)
		if err != nil {
			return err
		}
		if claim.KeyID != keyID {
			return core.ClaimHeldRefusal(id, *claim, d.claimant.loc, d.claimant.tr)
		}
	}
	return nil
}

// claimKeyIDOnConn is core.ClaimKeyID for this call.
func (d *DB) claimKeyIDOnConn(ctx context.Context, c *sql.Conn) (int64, error) {
	var found int64
	if d.keyCaller.ID == 0 && d.claimant.presentedHash != "" {
		row, err := oneRow(ctx, c, "SELECT id FROM main.client_key WHERE key_hash=? AND revoked_at IS NULL",
			d.claimant.presentedHash)
		if err != nil {
			return 0, err
		}
		if row != nil {
			found = mustInt(row, "id")
		}
	}
	return core.ClaimKeyID(d.keyCaller.ID, d.claimant.presentedHash != "", found), nil
}
