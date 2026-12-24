// The approval of the control bridge cited by a key with a reach (#909): the check of the notes chat under a reach,
// applied to a bridge message. It must be the owner's, recent and never used; every other case answers the one refusal,
// which shows nothing of the message, and nothing is stored for it.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

// CheckScopedBridgeApproval verifies the bridge message a key with a reach cites (core.VerifyScopedBridgeApproval),
// then what it names (#796), and records and claims it in one transaction. A dry run writes nothing.
func (d *DB) CheckScopedBridgeApproval(ctx context.Context, req BridgeApprovalRequest, dryRun bool,
	tr *core.Translator) (ApprovalRecord, error) {
	refused := core.ScopedApprovalRefusal(core.ApprovalAskBridge, tr)
	read, readReply := req.Read, req.ReadMessage
	// the message the approval answers is read for what it names: its failure answers the same refusal
	req.ReadMessage = func(ctx context.Context, id int64) (*core.BridgeMessage, error) {
		message, err := readReply(ctx, id)
		if scopedReadFailed(err) {
			return nil, refused
		}
		return message, err
	}
	// a bridge that denies the reading, fails on it or holds no such message answers like any other refusal
	req.Read = func(ctx context.Context) (*core.BridgeMessage, error) {
		message, err := read(ctx)
		if scopedReadFailed(err) || (err == nil && message == nil) {
			return nil, refused
		}
		return message, err
	}
	record, message, check, err := d.scopedBridgeMessage(ctx, req, refused)
	if err != nil {
		return ApprovalRecord{}, err
	}
	used := false
	if record.ID != 0 {
		if err := d.readConn(ctx, func(c *sql.Conn) error {
			used, err = d.scopedApprovalRowUsedOnConn(ctx, c, record.ID)
			return err
		}); err != nil {
			return ApprovalRecord{}, err
		}
	}
	// before the designations: a message that does not count tells nothing of what it names
	if err := core.VerifyScopedBridgeApproval(check, used, req.Now, tr); err != nil {
		return ApprovalRecord{}, err
	}
	if err := d.RequireBridgeDesignations(ctx, req, message); err != nil {
		return ApprovalRecord{}, err
	}
	if dryRun {
		return record, nil
	}
	stored := record.ID != 0 && message == nil // already stored as verified: the bridge was not read
	err = d.tx(ctx, func(c *sql.Conn) error {
		if !stored {
			id, err := recordBridgeApprovalOnConn(ctx, c, req, check)
			if err != nil {
				return err
			}
			record.ID = id
		}
		// again inside the transaction: two concurrent commands never both use it
		used, err := d.scopedApprovalRowUsedOnConn(ctx, c, record.ID)
		if err != nil {
			return err
		}
		if used {
			return refused
		}
		return d.claimScopedApprovalOnConn(ctx, c, record.ID, req.Now)
	})
	if err != nil {
		return ApprovalRecord{}, err
	}
	return record, nil
}

// scopedReadFailed says a reading of the bridge ended in a refusal or a failure of the bridge.
func scopedReadFailed(err error) bool {
	var refusal *core.RefusalsError
	return errors.As(err, &refusal) || core.IsBridgeFailure(err)
}

// scopedBridgeMessage is the message a key with a reach cites: its stored row when it was already verified, the bridge
// left unread (a nil message), else the bridge answer, not recorded. The record keeps the id of a stored row.
func (d *DB) scopedBridgeMessage(ctx context.Context, req BridgeApprovalRequest,
	refused error) (ApprovalRecord, *core.BridgeMessage, core.ApprovalCheck, error) {
	var none core.ApprovalCheck
	record, found, err := d.approvalOfMessage(ctx, req.Thread, req.Message)
	if err != nil {
		return ApprovalRecord{}, nil, none, err
	}
	// a stored row of another source (`thread 0` names the rows of the notes chat) is not a bridge message
	if found && record.Source != core.ApprovalSourceBridge {
		return ApprovalRecord{}, nil, none, refused
	}
	if found && record.CheckStatus == core.ApprovalStatusVerified {
		check := core.ApprovalCheck{Status: record.CheckStatus}
		if record.SaidAt != nil {
			check.SaidAt = *record.SaidAt
		}
		return record, nil, check, nil
	}
	author, err := req.ExpectedAuthor()
	if err != nil {
		return ApprovalRecord{}, nil, none, err
	}
	message, err := req.Read(ctx)
	if err != nil {
		return ApprovalRecord{}, nil, none, err
	}
	check := core.VerifyBridgeApproval(message, strconv.FormatInt(req.Thread, 10), author)
	return ApprovalRecord{ID: record.ID, Thread: req.Thread, Message: req.Message, CheckStatus: check.Status,
		Source: core.ApprovalSourceBridge, Author: optionalTextPtr(check.Author),
		SaidAt: optionalTextPtr(check.SaidAt), Citation: &check.Quote}, message, check, nil
}
