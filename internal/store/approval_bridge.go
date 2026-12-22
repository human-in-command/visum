// The storage side of an approval verified through the control bridge (ported from `controler` of
// `assistant/paroles.py`): an approval already verified is answered from the database without a bridge call;
// otherwise the bridge is read once, outside any transaction, and its answer is recorded whatever the check says.
// The refusal of an approval that does not count is the caller's, after this record, as in Python where the row
// stays stored.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

// BridgeApprovalRequest is one approval to verify through the bridge.
type BridgeApprovalRequest struct {
	Thread  int64
	Message int64
	Now     string
	// ExpectedAuthor is the configured owner author, asked only when the bridge must be read: a missing setting
	// is its failure.
	ExpectedAuthor func() (string, error)
	// Read asks the bridge for the message; its failures are answered as they stand.
	Read func(ctx context.Context) (*core.BridgeMessage, error)
	// ReadMessage asks the bridge for another message of the same thread: the one the approval answers (#796).
	ReadMessage func(ctx context.Context, message int64) (*core.BridgeMessage, error)
}

// CheckBridgeApproval verifies the approval of a bridge message and answers its stored row: the one already
// verified when there is one, else the bridge answer recorded (inserted, or the stored row updated).
func (d *DB) CheckBridgeApproval(ctx context.Context, req BridgeApprovalRequest) (ApprovalRecord, error) {
	existing, found, err := d.approvalOfMessage(ctx, req.Thread, req.Message)
	if err != nil {
		return ApprovalRecord{}, err
	}
	if found && existing.CheckStatus == core.ApprovalStatusVerified {
		return existing, d.RequireBridgeDesignations(ctx, req, nil)
	}
	author, err := req.ExpectedAuthor()
	if err != nil {
		return ApprovalRecord{}, err
	}
	message, err := req.Read(ctx)
	if err != nil {
		return ApprovalRecord{}, err
	}
	check := core.VerifyBridgeApproval(message, strconv.FormatInt(req.Thread, 10), author)
	if check.Status == core.ApprovalStatusVerified {
		if err := d.RequireBridgeDesignations(ctx, req, message); err != nil {
			return ApprovalRecord{}, err
		}
	}
	var recorded ApprovalRecord
	err = d.tx(ctx, func(c *sql.Conn) error {
		id, err := recordBridgeApprovalOnConn(ctx, c, req, check)
		if err != nil {
			return err
		}
		row, err := oneRow(ctx, c, "SELECT * FROM parole WHERE id=?", id)
		if err != nil {
			return err
		}
		recorded = approvalFromRow(row)
		return nil
	})
	return recorded, err
}

// CheckBridgeApprovalDryRun verifies a bridge approval without writing to SQLite (`stocker=False`): returns a cached
// verified row or reads the bridge once and returns an unsaved record.
func (d *DB) CheckBridgeApprovalDryRun(ctx context.Context, req BridgeApprovalRequest) (ApprovalRecord, error) {
	existing, found, err := d.approvalOfMessage(ctx, req.Thread, req.Message)
	if err != nil {
		return ApprovalRecord{}, err
	}
	if found && existing.CheckStatus == core.ApprovalStatusVerified {
		return existing, d.RequireBridgeDesignations(ctx, req, nil)
	}
	author, err := req.ExpectedAuthor()
	if err != nil {
		return ApprovalRecord{}, err
	}
	message, err := req.Read(ctx)
	if err != nil {
		return ApprovalRecord{}, err
	}
	check := core.VerifyBridgeApproval(message, strconv.FormatInt(req.Thread, 10), author)
	if check.Status == core.ApprovalStatusVerified {
		if err := d.RequireBridgeDesignations(ctx, req, message); err != nil {
			return ApprovalRecord{}, err
		}
	}
	record := ApprovalRecord{
		Thread: req.Thread, Message: req.Message, CheckStatus: check.Status, Source: core.ApprovalSourceBridge,
	}
	if check.Status != core.ApprovalStatusNotFound {
		record.Author = optionalTextPtr(check.Author)
		record.SaidAt = optionalTextPtr(check.SaidAt)
		record.Citation = &check.Quote
	}
	if found {
		record.ID = existing.ID
	}
	return record, nil
}

func optionalTextPtr(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// approvalOfMessage reads the stored approval of one bridge message.
func (d *DB) approvalOfMessage(ctx context.Context, thread, message int64) (ApprovalRecord, bool, error) {
	var record ApprovalRecord
	found := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM parole WHERE canal_fil=? AND canal_msg=?", thread, message)
		if err != nil || row == nil {
			return err
		}
		record, found = approvalFromRow(row), true
		return nil
	})
	return record, found, err
}

// recordBridgeApprovalOnConn stores the check of a bridge message: the stored row updated, or a new one.
func recordBridgeApprovalOnConn(ctx context.Context, c *sql.Conn, req BridgeApprovalRequest,
	check core.ApprovalCheck) (int64, error) {
	var author, saidAt, quote any
	if check.Status != core.ApprovalStatusNotFound {
		author, saidAt, quote = nullString(check.Author), nullString(check.SaidAt), check.Quote
	}
	existing, err := oneRow(ctx, c, "SELECT id FROM parole WHERE canal_fil=? AND canal_msg=?", req.Thread, req.Message)
	if err != nil {
		return 0, err
	}
	if existing != nil {
		id := mustInt(existing, "id")
		if _, err := c.ExecContext(ctx, "UPDATE parole SET auteur=?, dite_le=?, citation=?, statut_verif=?, "+
			"verifiee_le=? WHERE id=?", author, saidAt, quote, check.Status, req.Now, id); err != nil {
			return 0, fmt.Errorf("update the bridge approval: %w", err)
		}
		return id, nil
	}
	if _, err := c.ExecContext(ctx, "INSERT INTO parole (auteur, dite_le, citation, statut_verif, verifiee_le, "+
		"canal_fil, canal_msg, source) VALUES (?,?,?,?,?,?,?,?)", author, saidAt, quote, check.Status, req.Now,
		req.Thread, req.Message, core.ApprovalSourceBridge); err != nil {
		return 0, fmt.Errorf("record the bridge approval: %w", err)
	}
	var id int64
	if err := c.QueryRowContext(ctx, "SELECT last_insert_rowid()").Scan(&id); err != nil {
		return 0, fmt.Errorf("read the id of the bridge approval: %w", err)
	}
	return id, nil
}
