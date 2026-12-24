// The single use of the owner's approval (#742): an approval verified for a gated write is claimed in `parole_usage`
// as it is verified, and the claim is dropped when the command then fails. Whether an approval was already used
// reads every write it can back: a claim, a proposal decision, a mail send, a switch of signature mark. The rules are
// the pure core's (`core.ApprovalUseRefusals`); this file runs the SQL around them.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// approvalUsedQueries each find one write an approval already backs: a claim of a gated write, an answer to a
// proposal, a mail really sent, a switch of signature mark. They read `main`: a use out of a key's reach (#721) is a
// use all the same.
var approvalUsedQueries = []string{
	"SELECT id FROM main.parole_usage WHERE parole_id=?",
	"SELECT id FROM main.reponse_titulaire WHERE parole_id=? AND proposition_id IS NOT NULL",
	guardApprovalSQL,
	"SELECT id FROM main.historique WHERE table_nom='envoi' AND champ='marque' AND parole_id=?",
}

// approvalUsedOnConn reports whether the approval already backs any write.
func approvalUsedOnConn(ctx context.Context, c *sql.Conn, approvalID int64) (bool, error) {
	for _, query := range approvalUsedQueries {
		row, err := oneRow(ctx, c, query, approvalID)
		if err != nil {
			return false, err
		}
		if row != nil {
			return true, nil
		}
	}
	return false, nil
}

// approvalClaimedOnConn reports whether a gated write already claimed the approval.
func approvalClaimedOnConn(ctx context.Context, c *sql.Conn, approvalID int64) (bool, error) {
	row, err := oneRow(ctx, c, approvalUsedQueries[0], approvalID)
	return row != nil, err
}

// ApprovalClaimed reports whether a gated write (`parole_usage`) already used the approval: the proposal, mail and
// mark paths, which keep their own links, refuse it too.
func (d *DB) ApprovalClaimed(ctx context.Context, approvalID int64) (bool, error) {
	if d.callClaims[approvalID] {
		return false, nil
	}
	claimed := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		claimed, err = approvalClaimedOnConn(ctx, c, approvalID)
		return err
	})
	return claimed, err
}

// ReleaseApproval drops the claim of an approval whose command failed after the gate: the owner's approval is not
// spent on a write that did not happen.
func (d *DB) ReleaseApproval(ctx context.Context, approvalID int64) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "DELETE FROM parole_usage WHERE parole_id=?", approvalID); err != nil {
			return fmt.Errorf("release the approval #%d: %w", approvalID, err)
		}
		return nil
	})
}

// CheckCitedApproval refuses a verified approval too old to be cited, or already spent. Nothing is written.
func (d *DB) CheckCitedApproval(ctx context.Context, record ApprovalRecord, now string, tr *core.Translator) error {
	return d.readConn(ctx, func(c *sql.Conn) error { return d.citedApprovalOnConn(ctx, c, record, now, tr) })
}

// ClaimCitedApproval is CheckCitedApproval then the claim for this call, in one BEGIN IMMEDIATE transaction, so two
// concurrent commands never both use the approval.
func (d *DB) ClaimCitedApproval(ctx context.Context, record ApprovalRecord, now string, tr *core.Translator) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		if err := d.citedApprovalOnConn(ctx, c, record, now, tr); err != nil {
			return err
		}
		return d.claimApprovalOnConn(ctx, c, record.ID, now)
	})
}

func (d *DB) citedApprovalOnConn(ctx context.Context, c *sql.Conn, record ApprovalRecord, now string,
	tr *core.Translator) error {
	used := false
	if record.ID != 0 {
		var err error
		if used, err = d.approvalSpentOnConn(ctx, c, record.ID); err != nil {
			return err
		}
	}
	if refusals := core.ApprovalUseRefusals(record.Row(), used, now, tr); len(refusals) > 0 {
		return core.NewRefusals(refusals...)
	}
	return nil
}
