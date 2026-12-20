// The native message and reading writes (ported from `assistant/services_etat.py` and
// `assistant/services_lecture.py`, issue #453): `message confirm` decides every `to_confirm`
// message of a conversation at once, `message sender` corrects who wrote a message (the owner's
// approval backing an `owner` value), and `reading seen` closes the old unread messages on the
// owner's approval. Each command writes in one transaction, journaling into `message_statut` and
// `historique` as the reference does; a refusal writes nothing.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	"github.com/human-in-command/visum/internal/core"
)

// MessageConfirmResult is the answer of `message confirm` (`message_confirmer`).
type MessageConfirmResult struct {
	Conversation int64
	Status       string // "clos" or "a_repondre", as stored
	IDs          []int64
	CoveredBy    []int64 // the covering replies, sorted and deduplicated
}

// MessageConfirm settles every `to_confirm` message of one conversation at once (`message_confirmer`,
// visum#132): settled closes them with the coded `settled_by_reply #N` reason, to_reply moves them to
// a_repondre. Messages received after the covering reply are not touched. The whole decision is one
// transaction over the shared triage list.
func (d *DB) MessageConfirm(ctx context.Context, conversation int64, settled bool, by, at string) (MessageConfirmResult, error) {
	pairs, err := d.TriageList(ctx, TriageOptions{})
	if err != nil {
		return MessageConfirmResult{}, err
	}
	type pick struct {
		id        int64
		coveredBy int64
	}
	picks := []pick{}
	for _, pair := range pairs {
		if pair.Message.ChannelID == nil || *pair.Message.ChannelID != conversation ||
			pair.State.State != core.StateToConfirm {
			continue
		}
		covered := int64(0)
		if pair.State.CoveredBy != nil {
			covered = *pair.State.CoveredBy
		}
		picks = append(picks, pick{id: pair.Message.ID, coveredBy: covered})
	}
	status := "a_repondre" //nolint:misspell // stored status value, shared with Python
	if settled {
		status = "clos"
	}
	err = d.tx(ctx, func(c *sql.Conn) error {
		for _, p := range picks {
			reason := ""
			if settled {
				reason = core.SettledByReplyText(p.coveredBy)
			}
			if err := d.AddStateOnConn(ctx, c, "message_statut", p.id, status, by, reason, 0, at); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return MessageConfirmResult{}, err
	}
	ids := make([]int64, len(picks))
	coveredSet := map[int64]bool{}
	for i, p := range picks {
		ids[i] = p.id
		coveredSet[p.coveredBy] = true
	}
	covered := make([]int64, 0, len(coveredSet))
	for id := range coveredSet {
		covered = append(covered, id)
	}
	sort.Slice(covered, func(i, j int) bool { return covered[i] < covered[j] })
	return MessageConfirmResult{Conversation: conversation, Status: status, IDs: ids, CoveredBy: covered}, nil
}

// MessageSenderRow is the message row `message sender` reads before correcting it.
type MessageSenderRow struct {
	ID         int64
	ChannelID  *int64
	ReceivedAt *string
	Sender     *string // the stored `emetteur`, nil when it is not established
}

// MessageSender reads one message row for `message sender`; ErrMessageNotFound names the absent id.
func (d *DB) MessageSender(ctx context.Context, id int64) (MessageSenderRow, error) {
	var row MessageSenderRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		msgrow, err := oneRow(ctx, c, "SELECT id, canal_id, recu_le, emetteur FROM message WHERE id=?", id)
		if err != nil || msgrow == nil {
			return err
		}
		row = MessageSenderRow{ID: mustInt(msgrow, "id"), ChannelID: intPtr(msgrow, "canal_id"),
			ReceivedAt: textPtr(msgrow, "recu_le"), Sender: textPtr(msgrow, "emetteur")}
		return nil
	})
	if err != nil {
		return MessageSenderRow{}, err
	}
	if row.ID == 0 {
		return MessageSenderRow{}, fmt.Errorf("%w: #%d", ErrMessageNotFound, id)
	}
	return row, nil
}

// MessageSenderSet corrects who wrote a message (`message_emetteur`): the value is journaled into
// `historique` with the approval backing it. A value already posed changes nothing and writes nothing.
func (d *DB) MessageSenderSet(ctx context.Context, id int64, value, by string, paroleID int64, row MessageSenderRow) (bool, error) {
	if row.Sender != nil && *row.Sender == value {
		return false, nil
	}
	err := d.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE message SET emetteur=? WHERE id=?", value, id); err != nil {
			return fmt.Errorf("correct the sender of message #%d: %w", id, err)
		}
		return d.historizeOnConn(ctx, c, "message", id, "emetteur", row.Sender, value, by, paroleID)
	})
	if err != nil {
		return false, err
	}
	return true, nil
}
