// Each command writes in one transaction and journals it; a refusal writes nothing.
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

type MessageConfirmResult struct {
	Conversation int64
	Status       string // "clos" or "a_repondre", as stored
	IDs          []int64
	CoveredBy    []int64
}

// Messages received after the covering reply are not touched (visum#132).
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

type MessageSenderRow struct {
	ID         int64
	ChannelID  *int64
	ReceivedAt *string
	Sender     *string // the stored `emetteur`, nil when it is not established
}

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

// The row is re-read inside the transaction; a value already set writes nothing.
func (d *DB) MessageSenderSet(ctx context.Context, id int64, value, by string, paroleID int64) (bool, error) {
	changed := false
	err := d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		fields, err := d.updateTracedOnConn(ctx, c, "message", id, by, paroleID,
			Field{Name: "emetteur", Value: value}) //nolint:misspell // column name shared with Python
		if err != nil {
			return err
		}
		changed = len(fields) > 0
		return nil
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}
