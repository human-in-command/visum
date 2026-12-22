// The single use of the owner's approval (#742): an approval verified for a gated write is claimed in `parole_usage`
// before the write runs, and the claim is dropped when the command then fails. Whether an approval was already used
// reads every write it can back: a claim, a proposal decision, a mail send, a switch of signature mark. The rules are
// the pure core's (`core.ApprovalUseRefusals`); this file runs the SQL around them.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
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

// ApprovalUsedAnywhere reports whether the approval already backs a write of any kind: it then authorizes no other.
func (d *DB) ApprovalUsedAnywhere(ctx context.Context, approvalID int64) (bool, error) {
	if d.scopedClaims[approvalID] {
		return false, nil
	}
	used := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		used, err = approvalUsedOnConn(ctx, c, approvalID)
		return err
	})
	return used, err
}

// ApprovalClaimed reports whether a gated write (`parole_usage`) already used the approval: the proposal, mail and
// mark paths, which keep their own links, refuse it too.
func (d *DB) ApprovalClaimed(ctx context.Context, approvalID int64) (bool, error) {
	if d.scopedClaims[approvalID] {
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

// ClaimApproval claims the approval for one gated write, in one BEGIN IMMEDIATE transaction: false, nothing written,
// when it already backs a write, so two concurrent commands never both use it.
func (d *DB) ClaimApproval(ctx context.Context, approvalID int64, command, now string) (bool, error) {
	if d.scopedClaims[approvalID] {
		return true, nil // claimed when the key with a reach cited it
	}
	claimed := false
	err := d.tx(ctx, func(c *sql.Conn) error {
		used, err := approvalUsedOnConn(ctx, c, approvalID)
		if err != nil || used {
			return err
		}
		if _, err := c.ExecContext(ctx, "INSERT INTO parole_usage (parole_id, commande, le) VALUES (?,?,?)",
			approvalID, command, now); err != nil {
			return fmt.Errorf("claim the approval #%d: %w", approvalID, err)
		}
		claimed = true
		return nil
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
