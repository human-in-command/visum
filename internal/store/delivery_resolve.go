// The native `delivery resolve` write (ported from `envoi_resoudre` of `assistant/services_envoi_reprise.py` and
// `clore_rafale_envoi` of `assistant/services_envoi.py`): the agent verified in the conversation whether an uncertain
// send went out. A send that went out is completed, its proposal and message are marked sent, and the burst it covers
// is closed, and what the pre-flight behind it put off is tied to it (`attacher_envoi` of
// `assistant/services_qualification.py`); a send that did not go out frees the pre-flight the reservation consumed and
// is deleted. One transaction.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// ErrDeliveryNotUncertain refuses a send that is not an uncertain reservation, or that is not there.
var ErrDeliveryNotUncertain = errors.New("send is not an uncertain reservation")

// uncertainDeliveryOnConn reads a send and answers it only when it is still an uncertain reservation.
func uncertainDeliveryOnConn(ctx context.Context, c *sql.Conn, id int64) (map[string]any, error) {
	row, err := oneRow(ctx, c, "SELECT * FROM envoi WHERE id=?", id)
	if err != nil {
		return nil, err
	}
	if row == nil || !core.IsUncertainDelivery(mustInt(row, "simule") != 0, textPtr(row, "ref_message") != nil,
		intPtr(row, "http") != nil) {
		return nil, fmt.Errorf("%w: #%d", ErrDeliveryNotUncertain, id)
	}
	return row, nil
}

// DeliveryResolution is what the agent verified: the send, its outcome, the reference they give for a send that went
// out, and the two reasons the journals keep, already worded.
type DeliveryResolution struct {
	ID              int64
	Outcome         string
	MessageRef      string
	By              string
	Now             string
	ConfirmedReason string // the status reason of the message of a send confirmed as gone
	DeletedReason   string // the journal note of a reservation deleted as not sent
	Translator      *core.Translator
}

// DeliveryResolutionResult lists the burst messages a send confirmed as gone closed, and the qualifications its
// pre-flight still owes (nil when none), with their reminder.
type DeliveryResolutionResult struct {
	ClosedIDs []int64
	Deferred  *core.OwedQualifications
}

// ResolveDelivery settles an uncertain send in one transaction. A send that is no longer uncertain writes nothing.
func (d *DB) ResolveDelivery(ctx context.Context, in DeliveryResolution) (DeliveryResolutionResult, error) {
	var out DeliveryResolutionResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		send, err := uncertainDeliveryOnConn(ctx, c, in.ID)
		if err != nil {
			return err
		}
		if in.Outcome == core.DeliverySent {
			if out.ClosedIDs, err = d.confirmDeliverySent(ctx, c, send, in); err != nil {
				return err
			}
			out.Deferred, err = attachResolvedQualifications(ctx, c, in)
			return err
		}
		return d.freeDeliveryNotSent(ctx, c, in)
	})
	return out, err
}

// confirmDeliverySent completes the send, marks its proposal and message sent, and closes the burst it covers.
func (d *DB) confirmDeliverySent(ctx context.Context, c *sql.Conn, send map[string]any, in DeliveryResolution) ([]int64, error) {
	if _, err := c.ExecContext(ctx, "UPDATE envoi SET ref_message=?, http=? WHERE id=?",
		core.ConfirmedSentReference(in.MessageRef), 200, in.ID); err != nil {
		return nil, fmt.Errorf("complete send #%d: %w", in.ID, err)
	}
	if !core.ChangesMessageState(rowString(send, "type")) {
		return []int64{}, nil
	}
	proposalID := intPtr(send, "proposition_id")
	if proposalID != nil {
		if _, err := d.updateTracedOnConn(ctx, c, "proposition", *proposalID, in.By, 0,
			Field{Name: "etat", Value: "envoyee"}, Field{Name: "action", Value: "envoye"}); err != nil {
			return nil, err
		}
	}
	messageID, channelID := intPtr(send, "message_id"), intPtr(send, "canal_id")
	if messageID == nil {
		return []int64{}, nil
	}
	if err := d.AddStateOnConn(ctx, c, "message_statut", *messageID, "envoye", in.By, in.ConfirmedReason, 0, in.Now); err != nil {
		return nil, err
	}
	if channelID == nil {
		return []int64{}, nil
	}
	sentAt := rowString(send, "le")
	if sentAt == "" {
		sentAt = in.Now
	}
	return d.closeSendBurst(ctx, c, burstOfSend{channelID: *channelID, targetID: *messageID, sendID: in.ID,
		proposalID: proposalID, sentAt: sentAt}, in.By, in.Now)
}

// attachResolvedQualifications ties what the pre-flight that reserved the send put off to it, whatever the kind of the
// send: a reaction or a calendar write owes them too.
func attachResolvedQualifications(ctx context.Context, c *sql.Conn, in DeliveryResolution) (*core.OwedQualifications,
	error) {
	preflight, err := oneRow(ctx, c, "SELECT id FROM preflight WHERE envoi_id=?", in.ID)
	if err != nil || preflight == nil {
		return nil, err
	}
	return attachSendQualificationsOnConn(ctx, c, mustInt(preflight, "id"), in.ID, in.Now, in.Translator)
}

// freeDeliveryNotSent cancels the pre-flight the reservation consumed (a new send needs a new one, calendar writes
// included), deletes the reservation, and journals why.
func (d *DB) freeDeliveryNotSent(ctx context.Context, c *sql.Conn, in DeliveryResolution) error {
	if _, err := c.ExecContext(ctx, "UPDATE preflight SET etat='annule', envoi_id=NULL WHERE envoi_id=?", in.ID); err != nil {
		return fmt.Errorf("free the pre-flight of send #%d: %w", in.ID, err)
	}
	if _, err := c.ExecContext(ctx, "DELETE FROM envoi WHERE id=?", in.ID); err != nil {
		return fmt.Errorf("delete the reservation #%d: %w", in.ID, err)
	}
	return d.historizeOnConn(ctx, c, "envoi", in.ID, "reservation", "incertaine", in.DeletedReason, in.By, 0)
}

// burstOfSend is a completed send seen from its conversation.
type burstOfSend struct {
	channelID  int64
	targetID   int64
	sendID     int64
	proposalID *int64
	sentAt     string
}

// closeSendBurst is `clore_rafale_envoi`: the messages still proposed that the completed send covers get the status
// sent, with the coded reason naming the send. The target message itself was marked by the caller. by and now are
// whom and when the status lines name.
func (d *DB) closeSendBurst(ctx context.Context, c *sql.Conn, send burstOfSend, by, now string) ([]int64, error) {
	proposalRows, err := rowMap(ctx, c, "SELECT id, message_id, canal_id, etat, cree_le FROM proposition WHERE canal_id=?",
		send.channelID)
	if err != nil {
		return nil, err
	}
	proposals := make([]core.ProposalRecord, 0, len(proposalRows))
	for _, r := range proposalRows {
		p := core.ProposalRecord{ID: mustInt(r, "id"), State: rowString(r, "etat"), CreatedAt: rowString(r, "cree_le")}
		if id := intPtr(r, "message_id"); id != nil {
			p.MessageID = *id
		}
		if id := intPtr(r, "canal_id"); id != nil {
			p.ChannelID = *id
		}
		proposals = append(proposals, p)
	}
	own := int64(0)
	if send.proposalID != nil {
		own = *send.proposalID
	}
	proposalIDs, err := core.SendProposalIDs(own, send.targetID, proposals, send.sentAt)
	if err != nil {
		return nil, err
	}
	messages, err := burstMessages(ctx, c, send.channelID)
	if err != nil {
		return nil, err
	}
	statuses, err := proposedStatuses(ctx, c, send.channelID)
	if err != nil {
		return nil, err
	}
	ids, err := core.MessagesClosedBySend(core.SentBurst{TargetID: send.targetID, Messages: messages,
		ProposalIDs: proposalIDs, ProposedRows: statuses, Proposals: proposals, SentAt: send.sentAt})
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if err := d.AddStateOnConn(ctx, c, "message_statut", id, "envoye", by, core.BurstSendReason(send.sendID),
			0, now); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// burstMessages reads the messages of a conversation a burst is read from: those still proposed and the last 200.
func burstMessages(ctx context.Context, c *sql.Conn, channelID int64) ([]core.TriageMessage, error) {
	rows, err := rowMap(ctx, c, "SELECT id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id FROM message "+
		"WHERE canal_id=? AND (statut='propose' OR id IN ("+
		"SELECT id FROM message WHERE canal_id=? ORDER BY recu_le DESC, id DESC LIMIT 200))", channelID, channelID)
	if err != nil {
		return nil, err
	}
	out := make([]core.TriageMessage, 0, len(rows))
	for _, r := range rows {
		m := core.TriageMessage{ID: mustInt(r, "id"), Status: rowString(r, "statut"), ReceivedAt: rowString(r, "recu_le"),
			FromOwner: mustInt(r, "de_titulaire") != 0, AuthorPersonID: intPtr(r, "auteur_personne_id")}
		if sender := textPtr(r, "emetteur"); sender != nil {
			m.Sender, m.HasSender = *sender, true
		}
		out = append(out, m)
	}
	return out, nil
}

// proposedStatuses reads the status lines that put the messages of a conversation under a proposal.
func proposedStatuses(ctx context.Context, c *sql.Conn, channelID int64) ([]core.ProposedStatus, error) {
	rows, err := rowMap(ctx, c, "SELECT id, message_id, le, raison FROM message_statut WHERE statut='propose' AND "+
		"message_id IN (SELECT id FROM message WHERE canal_id=? AND statut='propose') ORDER BY le, id", channelID)
	if err != nil {
		return nil, err
	}
	out := make([]core.ProposedStatus, 0, len(rows))
	for _, r := range rows {
		out = append(out, core.ProposedStatus{ID: mustInt(r, "id"), MessageID: mustInt(r, "message_id"),
			Reason: rowString(r, "raison"), At: rowString(r, "le")})
	}
	return out, nil
}
