//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

type ProposalNotFoundError struct {
	ID int64
}

func (e *ProposalNotFoundError) Error() string {
	return fmt.Sprintf("%s: #%d", ErrProposalNotFound, e.ID)
}

func (e *ProposalNotFoundError) Unwrap() error { return ErrProposalNotFound }

type ProposalDropConflictError struct {
	ID     int64
	State  string
	Action string
}

func (e *ProposalDropConflictError) Error() string {
	return fmt.Sprintf("proposal #%d cannot be dropped (state=%s, action=%s)", e.ID, e.State, e.Action)
}

type ProposalDropInput struct {
	IDs           []int64
	MessageStatus string
	Reason        string
	By            string
	Now           string
	Translator    *core.Translator
}

type ProposalDropItem struct {
	ID            int64
	State         string
	MessageStatus string
	SettledIDs    []int64
}

const dropReasonField = "abandon"

// nil when no reason was given. The journal is not cut by a reach: the caller must have read the proposal first.
func dropReasonOnConn(ctx context.Context, c *sql.Conn, proposalID int64) (*string, error) {
	row, err := oneRow(ctx, c, "SELECT apres FROM historique WHERE table_nom='proposition' AND ligne_id=? AND champ=? "+
		"ORDER BY id DESC LIMIT 1", proposalID, dropReasonField)
	if err != nil || row == nil {
		return nil, err
	}
	return textPtr(row, "apres"), nil
}

// The words of the drop are read from the journal, never stored with the status: a purge of the proposal takes
// them. A caller who may not read the proposal (sealed, out of reach) gets the code alone.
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

// Every proposal is checked present and droppable, with no send of its own, before any write.
func (d *DB) loadDroppableProposals(ctx context.Context, c *sql.Conn, ids []int64,
	tr *core.Translator) ([]map[string]any, error) {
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
		answer, err := lastAnswerOnConn(ctx, c, mustInt(row, "id"))
		if err != nil {
			return nil, err
		}
		if !core.ProposalDroppable(state, action, answer) {
			return nil, &ProposalDropConflictError{ID: mustInt(row, "id"), State: state, Action: action}
		}
		if err := d.refuseReservedProposal(ctx, c, mustInt(row, "id"), tr); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

func (d *DB) DropProposals(ctx context.Context, in ProposalDropInput) ([]ProposalDropItem, error) {
	if len(in.IDs) == 0 {
		return nil, errors.New("at least one proposal id is required")
	}
	if err := d.readConn(ctx, func(c *sql.Conn) error {
		_, err := d.loadDroppableProposals(ctx, c, in.IDs, in.Translator)
		return err
	}); err != nil {
		return nil, err
	}
	out := make([]ProposalDropItem, 0, len(in.IDs))
	err := d.tx(ctx, func(c *sql.Conn) error {
		rows, err := d.loadDroppableProposals(ctx, c, in.IDs, in.Translator)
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
			if rowString(row, "etat") == core.ProposalStateDecided {
				if err := d.withdrawDecisionOnConn(ctx, c, id, in.By); err != nil {
					return err
				}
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

func (d *DB) withdrawDecisionOnConn(ctx context.Context, c *sql.Conn, proposalID int64, by string) error {
	right, err := rowMap(ctx, c, "SELECT id FROM reponse_titulaire WHERE proposition_id=? AND verdict=?",
		proposalID, core.VerdictRight)
	if err != nil {
		return err
	}
	for _, answer := range right {
		if _, err := d.updateTracedOnConn(ctx, c, "reponse_titulaire", mustInt(answer, "id"), by, 0,
			Field{Name: "verdict", Value: core.VerdictToObserve}); err != nil {
			return err
		}
	}
	if _, err := c.ExecContext(ctx, "UPDATE main.preflight SET etat='annule' WHERE etat IN ('ouvert','confirme') "+
		"AND json_extract(contexte, '$.'||?)=?", core.BoundProposalKey, proposalID); err != nil {
		return fmt.Errorf("cancel the pre-flights of proposal #%d: %w", proposalID, err)
	}
	return nil
}
