// The native `message backfill-bursts` store read and write (ported from
// `assistant/services_envoi.py:cmd_rafale_reprendre`, issue #606): collects proposed burst
// messages on conversations with completed non-simulated sends, plans the closures through
// `core.PlanBurstClosures`, and when `--apply` is asked, records each closure as sent in one
// transaction.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// BackfillBurstsResult is the plan of proposed burst messages closed or ready to close
// (`cmd_rafale_reprendre`).
type BackfillBurstsResult struct {
	Plan      []core.BurstClosure
	ClosedIDs []int64
}

// MessageBackfillBursts plans (and when apply is true, writes in one transaction) the closing of
// `propose` burst messages left open after a completed non-simulated send.
func (d *DB) MessageBackfillBursts(ctx context.Context, apply bool, by, at string) (BackfillBurstsResult, error) {
	var plan []core.BurstClosure
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		plan, err = loadBurstClosurePlan(ctx, c)
		return err
	})
	if err != nil {
		return BackfillBurstsResult{}, err
	}
	closedIDs := []int64{}
	if apply && len(plan) > 0 {
		if err := d.tx(ctx, func(c *sql.Conn) error {
			for _, item := range plan {
				if err := d.AddStateOnConn(ctx, c, "message_statut", item.MessageID, "envoye",
					by, item.Reason, 0, at); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return BackfillBurstsResult{}, err
		}
		closedIDs = make([]int64, len(plan))
		for i, item := range plan {
			closedIDs[i] = item.MessageID
		}
	}
	return BackfillBurstsResult{Plan: plan, ClosedIDs: closedIDs}, nil
}

// loadBurstClosurePlan reads all inputs required by `core.PlanBurstClosures` for every channel
// that currently holds at least one proposed message.
func loadBurstClosurePlan(ctx context.Context, c *sql.Conn) ([]core.BurstClosure, error) {
	channelRows, err := rowMap(ctx, c, "SELECT DISTINCT canal_id FROM message WHERE statut='propose'")
	if err != nil {
		return nil, err
	}
	channelIDs := make([]int64, 0, len(channelRows))
	for _, r := range channelRows {
		if id := intPtr(r, "canal_id"); id != nil {
			channelIDs = append(channelIDs, *id)
		}
	}
	if len(channelIDs) == 0 {
		return []core.BurstClosure{}, nil
	}
	ph := placeHolders(len(channelIDs))
	args := intArgs(channelIDs)
	sendRows, err := rowMap(ctx, c,
		"SELECT id, proposition_id, message_id, canal_id, type, simule, http, ref_message, le FROM envoi "+
			"WHERE simule=0 AND type IN ('message','mail') AND (http IS NOT NULL OR ref_message IS NOT NULL) "+
			"AND canal_id IN ("+ph+")", args...)
	if err != nil {
		return nil, err
	}
	proposalRows, err := rowMap(ctx, c,
		"SELECT id, message_id, canal_id, etat, cree_le FROM proposition WHERE canal_id IN ("+ph+")", args...)
	if err != nil {
		return nil, err
	}
	messageRows, err := rowMap(ctx, c,
		"SELECT id, canal_id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id FROM message "+
			"WHERE canal_id IN ("+ph+")", args...)
	if err != nil {
		return nil, err
	}
	statusRows, err := rowMap(ctx, c,
		"SELECT id, message_id, le, raison FROM message_statut "+
			"WHERE statut='propose' AND message_id IN ("+
			"SELECT id FROM message WHERE canal_id IN ("+ph+") AND statut='propose') ORDER BY le, id", args...)
	if err != nil {
		return nil, err
	}
	return core.PlanBurstClosures(
		burstSendRecords(sendRows),
		burstProposalRecords(proposalRows),
		burstMessagesByChannel(messageRows),
		burstProposedStatuses(statusRows),
	)
}

func burstSendRecords(rows []map[string]any) []core.SendRecord {
	out := make([]core.SendRecord, 0, len(rows))
	for _, r := range rows {
		s := core.SendRecord{
			ID:          mustInt(r, "id"),
			Kind:        rowString(r, "type"),
			Simulated:   mustInt(r, "simule") != 0,
			ExternalRef: rowString(r, "ref_message"),
			SentAt:      rowString(r, "le"),
		}
		if id := intPtr(r, "proposition_id"); id != nil {
			s.ProposalID = *id
		}
		if id := intPtr(r, "message_id"); id != nil {
			s.MessageID = *id
		}
		if id := intPtr(r, "canal_id"); id != nil {
			s.ChannelID = *id
		}
		if h := intPtr(r, "http"); h != nil {
			v := int(*h)
			s.HTTPStatus = &v
		}
		out = append(out, s)
	}
	return out
}

func burstProposalRecords(rows []map[string]any) []core.ProposalRecord {
	out := make([]core.ProposalRecord, 0, len(rows))
	for _, r := range rows {
		p := core.ProposalRecord{
			ID:        mustInt(r, "id"),
			State:     rowString(r, "etat"),
			CreatedAt: rowString(r, "cree_le"),
		}
		if id := intPtr(r, "message_id"); id != nil {
			p.MessageID = *id
		}
		if id := intPtr(r, "canal_id"); id != nil {
			p.ChannelID = *id
		}
		out = append(out, p)
	}
	return out
}

func burstMessagesByChannel(rows []map[string]any) map[int64][]core.TriageMessage {
	byChannel := map[int64][]core.TriageMessage{}
	for _, r := range rows {
		cid := mustInt(r, "canal_id")
		m := core.TriageMessage{
			ID:             mustInt(r, "id"),
			Status:         rowString(r, "statut"),
			ReceivedAt:     rowString(r, "recu_le"),
			FromOwner:      mustInt(r, "de_titulaire") != 0,
			AuthorPersonID: intPtr(r, "auteur_personne_id"),
		}
		if sender := textPtr(r, "emetteur"); sender != nil {
			m.Sender, m.HasSender = *sender, true
		}
		byChannel[cid] = append(byChannel[cid], m)
	}
	return byChannel
}

func burstProposedStatuses(rows []map[string]any) []core.ProposedStatus {
	out := make([]core.ProposedStatus, 0, len(rows))
	for _, r := range rows {
		out = append(out, core.ProposedStatus{
			ID:        mustInt(r, "id"),
			MessageID: mustInt(r, "message_id"),
			Reason:    rowString(r, "raison"),
			At:        rowString(r, "le"),
		})
	}
	return out
}
