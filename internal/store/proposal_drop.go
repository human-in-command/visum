// The native `proposal drop` write (ported from `cmd_ranger` of `assistant/services_brouillon.py`):
// verifies every requested proposal before writing anything, marks them abandoned in one
// transaction, records any reason in `historique`, and settles covered messages via
// `settleWaitingMessages`.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// ProposalNotFoundError identifies the missing proposal ID when loading one or more proposals.
type ProposalNotFoundError struct {
	ID int64
}

func (e *ProposalNotFoundError) Error() string {
	return fmt.Sprintf("%s: #%d", ErrProposalNotFound, e.ID)
}

func (e *ProposalNotFoundError) Unwrap() error { return ErrProposalNotFound }

// ProposalDropConflictError refuses dropping a proposal that is not open and asked to the owner.
type ProposalDropConflictError struct {
	ID     int64
	State  string
	Action string
}

func (e *ProposalDropConflictError) Error() string {
	return fmt.Sprintf("proposal #%d cannot be dropped (state=%s, action=%s)", e.ID, e.State, e.Action)
}

// ProposalDropInput is one `proposal drop` write: deduplicated proposal IDs, the status settled
// messages receive, the optional reason for `historique`, the actor, and the UTC timestamp.
type ProposalDropInput struct {
	IDs           []int64
	MessageStatus string
	Reason        string
	By            string
	Now           string
}

// ProposalDropItem is the outcome of one dropped proposal.
type ProposalDropItem struct {
	ID            int64
	State         string
	MessageStatus string
	SettledIDs    []int64
}

// dropReasonField is the `historique` field of a proposal that keeps why it was dropped.
const dropReasonField = "abandon"

// dropReasonOnConn is why a proposal was dropped, nil when no reason was given. The journal is not cut by a reach:
// the caller has read the proposal first.
func dropReasonOnConn(ctx context.Context, c *sql.Conn, proposalID int64) (*string, error) {
	row, err := oneRow(ctx, c, "SELECT apres FROM historique WHERE table_nom='proposition' AND ligne_id=? AND champ=? "+
		"ORDER BY id DESC LIMIT 1", proposalID, dropReasonField)
	if err != nil || row == nil {
		return nil, err
	}
	return textPtr(row, "apres"), nil
}

// statusReasonOnConn is a status reason as `message show` gives it: after `proposal_dropped #N` come the words of
// the drop, read from the journal and never stored with the status, so that a purge of the proposal takes them with
// it. A caller who may not read the proposal (sealed, out of reach) gets the code alone.
func statusReasonOnConn(ctx context.Context, c *sql.Conn, reason *string) (*string, error) {
	if reason == nil {
		return nil, nil
	}
	proposalID, ok := core.DroppedProposalID(*reason)
	if !ok {
		return reason, nil
	}
	row, err := oneRow(ctx, c, proposalShowRowSQL(), proposalID)
	if err != nil || row == nil {
		return reason, err
	}
	words, err := dropReasonOnConn(ctx, c, proposalID)
	if err != nil || words == nil {
		return reason, err
	}
	full := *reason + ": " + *words
	return &full, nil
}

// loadDroppableProposals loads every requested proposal in order and verifies all of them are
// present, open, and asked to the owner before any write begins.
func loadDroppableProposals(ctx context.Context, c *sql.Conn, ids []int64) ([]map[string]any, error) {
	rows := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		row, err := oneRow(ctx, c, "SELECT * FROM proposition WHERE id=?", id)
		if err != nil {
			return nil, err
		}
		if row == nil {
			return nil, &ProposalNotFoundError{ID: id}
		}
		rows = append(rows, row)
	}
	for _, row := range rows {
		state, action := rowString(row, "etat"), rowString(row, "action")
		if !core.ProposalDecidable(state, action) {
			return nil, &ProposalDropConflictError{ID: mustInt(row, "id"), State: state, Action: action}
		}
	}
	return rows, nil
}

// DropProposals marks the requested proposals as abandoned in one transaction, journals any
// non-empty reason in `historique`, and settles covered waiting messages.
func (d *DB) DropProposals(ctx context.Context, in ProposalDropInput) ([]ProposalDropItem, error) {
	if len(in.IDs) == 0 {
		return nil, errors.New("at least one proposal id is required")
	}
	if err := d.readConn(ctx, func(c *sql.Conn) error {
		_, err := loadDroppableProposals(ctx, c, in.IDs)
		return err
	}); err != nil {
		return nil, err
	}
	out := make([]ProposalDropItem, 0, len(in.IDs))
	err := d.tx(ctx, func(c *sql.Conn) error {
		rows, err := loadDroppableProposals(ctx, c, in.IDs)
		if err != nil {
			return err
		}
		settlement := core.Settlement{Status: in.MessageStatus, Code: core.ReasonProposalDropped}
		for _, row := range rows {
			id := mustInt(row, "id")
			if _, err := d.updateTracedOnConn(ctx, c, "proposition", id, in.By, 0,
				Field{Name: "etat", Value: core.ProposalStateDropped}); err != nil {
				return err
			}
			if in.Reason != "" {
				if err := d.historizeOnConn(ctx, c, "proposition", id, dropReasonField, nil, in.Reason, in.By, 0); err != nil {
					return err
				}
			}
			settled, err := d.settleWaitingMessages(ctx, c, row, settlement, id, in.By, 0, in.Now)
			if err != nil {
				return err
			}
			out = append(out, ProposalDropItem{
				ID:            id,
				State:         core.ProposalStateDropped,
				MessageStatus: in.MessageStatus,
				SettledIDs:    settled,
			})
		}
		return nil
	})
	return out, err
}
