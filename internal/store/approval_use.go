// The owner's approval is single use (#742): claimed as it is verified, the claim dropped if the command
// fails before the write it backs commits. Whether it was already used reads every write it can back.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// They read `main`: a use out of a key's reach (#721) is a use all the same.
var approvalUsedQueries = []string{
	"SELECT id FROM main.parole_usage WHERE parole_id=?",
	"SELECT id FROM main.reponse_titulaire WHERE parole_id=? AND proposition_id IS NOT NULL",
	guardApprovalSQL,
	"SELECT id FROM main.historique WHERE table_nom='envoi' AND champ='marque' AND parole_id=?",
}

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

func approvalClaimedOnConn(ctx context.Context, c *sql.Conn, approvalID int64) (bool, error) {
	row, err := oneRow(ctx, c, approvalUsedQueries[0], approvalID)
	return row != nil, err
}

// The proposal, mail and mark paths, which keep their own links, refuse a claimed approval too.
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

// The owner's approval is not spent on a write that did not happen.
func (d *DB) ReleaseApproval(ctx context.Context, approvalID int64) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "DELETE FROM parole_usage WHERE parole_id=?", approvalID); err != nil {
			return fmt.Errorf("release the approval #%d: %w", approvalID, err)
		}
		return nil
	})
}

func (d *DB) KeepApproval(approvalID int64) { delete(d.callClaims, approvalID) }

func (d *DB) txKeeping(ctx context.Context, approvalID int64, fn func(*sql.Conn) error) error {
	if err := d.tx(ctx, fn); err != nil {
		return err
	}
	d.KeepApproval(approvalID)
	return nil
}

// Refuses an approval too old to be cited or already spent; writes nothing.
func (d *DB) CheckCitedApproval(ctx context.Context, record ApprovalRecord, now string, tr *core.Translator) error {
	return d.readConn(ctx, func(c *sql.Conn) error { return d.citedApprovalOnConn(ctx, c, record, now, tr) })
}

// One BEGIN IMMEDIATE transaction: two concurrent commands never both use the approval.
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
