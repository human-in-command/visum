// The completion of a send that went out (ported from the transaction that ends `cmd_envoyer` in
// `assistant/services_envoi.py`, with `marquer_canal_chaud` and `clore_rafale_envoi`, and from `attacher_envoi` of
// `assistant/services_qualification.py`). One transaction: the send row gets its reference, status and instant, its
// proposal and its message are marked sent, the burst it covers is closed, the reference is linked, a mark the owner
// switched is journaled, the conversation stays hot, and what the pre-flight put off is tied to the send.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// SendCompletion is a send that went out. MessageID is nil for a first message: no message is marked sent and no burst
// is closed, as `envoyer` of `assistant/services_chat.py` does. MessageRef is "" and Status 0 when the connector gave none: both are then
// stored as NULL. Mark is the mark the send left under, DefaultMark the one of the matrix; MarkApprovalID is the
// approval behind a switch (nil without). HotMinutes is how long a chat stays hot after a send.
type SendCompletion struct {
	SendID         int64
	ProposalID     int64
	MessageID      *int64
	ChannelID      int64
	System         string
	MessageRef     string
	Status         int
	Mark           string
	DefaultMark    string
	MarkApprovalID *int64
	HotMinutes     int
	Moved          bool // a first message whose created conversation was already known: ChannelID is that one
	PreflightID    int64
	By             string
	Now            string
	Translator     *core.Translator
}

// SendCompleted is what the completion found: the burst messages it closed, and the qualifications still owed after
// the send (nil when nothing is), with the reminder the send answers.
type SendCompleted struct {
	ClosedIDs []int64
	Deferred  *core.OwedQualifications
}

// CompleteSend records a send that went out, in one transaction.
func (d *DB) CompleteSend(ctx context.Context, in SendCompletion) (SendCompleted, error) {
	var out SendCompleted
	err := d.tx(ctx, func(c *sql.Conn) error {
		if err := d.completeSendRows(ctx, c, in); err != nil {
			return err
		}
		if in.Moved {
			if err := moveSendOnConn(ctx, c, in.SendID, in.ProposalID, in.ChannelID); err != nil {
				return err
			}
		}
		var err error
		if in.MessageID != nil {
			if out.ClosedIDs, err = d.closeSendBurst(ctx, c, burstOfSend{channelID: in.ChannelID,
				targetID: *in.MessageID, sendID: in.SendID, proposalID: &in.ProposalID, sentAt: in.Now}, in.By,
				in.Now); err != nil {
				return err
			}
		}
		if in.MessageRef != "" {
			if _, err := linkOnConn(ctx, c, "envoi", in.SendID, in.System, "message", in.MessageRef, ""); err != nil {
				return err
			}
		}
		if in.Mark != in.DefaultMark {
			var approval int64
			if in.MarkApprovalID != nil {
				approval = *in.MarkApprovalID
			}
			if err := d.historizeOnConn(ctx, c, "envoi", in.SendID, "marque", in.DefaultMark, in.Mark, in.By,
				approval); err != nil {
				return err
			}
		}
		if _, err := markChannelHotOnConn(ctx, c, in.ChannelID, in.Now, in.HotMinutes); err != nil {
			return err
		}
		out.Deferred, err = attachSendQualificationsOnConn(ctx, c, in.PreflightID, in.SendID, in.Now, in.Translator)
		return err
	})
	if err != nil {
		return SendCompleted{}, err
	}
	return out, nil
}

// completeSendRows gives the send row its proof, marks its proposal sent (journaled), and its message sent.
func (d *DB) completeSendRows(ctx context.Context, c *sql.Conn, in SendCompletion) error {
	var ref, status any
	if in.MessageRef != "" {
		ref = in.MessageRef
	}
	if in.Status != 0 {
		status = in.Status
	}
	if _, err := c.ExecContext(ctx, "UPDATE main.envoi SET ref_message=?, http=?, le=? WHERE id=?",
		ref, status, in.Now, in.SendID); err != nil {
		return fmt.Errorf("complete send #%d: %w", in.SendID, err)
	}
	if _, err := d.updateTracedOnConn(ctx, c, "proposition", in.ProposalID, in.By, 0,
		Field{Name: "action", Value: "envoye"}, Field{Name: "etat", Value: "envoyee"}); err != nil {
		return err
	}
	if in.MessageID == nil {
		return nil
	}
	return d.AddStateOnConn(ctx, c, "message_statut", *in.MessageID, "envoye", in.By,
		fmt.Sprintf("envoi #%d", in.SendID), 0, in.Now)
}

// markChannelHotOnConn keeps a chat hot after a send (`marquer_canal_chaud`): the end of its hot window moves on, and
// is written only when it changed. It answers the end, "" for a conversation that is not there or never hot.
func markChannelHotOnConn(ctx context.Context, c *sql.Conn, channelID int64, now string, minutes int) (string, error) {
	row, err := oneRow(ctx, c, "SELECT id, type, chaud_jusqu_a FROM canal WHERE id=?", channelID)
	if err != nil || row == nil {
		return "", err
	}
	current := rowString(row, "chaud_jusqu_a")
	end, err := core.HotAfterSend(rowString(row, "type"), current, now, minutes)
	if err != nil {
		return "", err
	}
	if end != current {
		if _, err := c.ExecContext(ctx, "UPDATE main.canal SET chaud_jusqu_a=? WHERE id=?", nullString(end),
			channelID); err != nil {
			return "", fmt.Errorf("keep the conversation #%d hot: %w", channelID, err)
		}
	}
	return end, nil
}

// attachSendQualificationsOnConn ties what a pre-flight put off to its send (`attacher_envoi`): each row gets the
// send, and the ones qualified meanwhile are lifted. It answers the reminder of what is still owed, nil when nothing
// is; the counts of a contact include this send.
func attachSendQualificationsOnConn(ctx context.Context, c *sql.Conn, preflightID, sendID int64, now string,
	tr *core.Translator) (*core.OwedQualifications, error) {
	rows, err := rowMap(ctx, c, "SELECT * FROM qualification_differee WHERE preflight_id=? AND envoi_id IS NULL "+
		"ORDER BY id", preflightID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	remaining := []core.DeferredQualification{}
	for _, row := range rows {
		rest, err := deferredRestante(ctx, c, row)
		if err != nil {
			return nil, err
		}
		var lifted any = now
		if rest != nil {
			lifted = nil
			remaining = append(remaining, rest.deferred())
		}
		if _, err := c.ExecContext(ctx, "UPDATE qualification_differee SET envoi_id=?, levee_le=? WHERE id=?",
			sendID, lifted, mustInt(row, "id")); err != nil {
			return nil, fmt.Errorf("tie the deferred qualification #%d to send #%d: %w", mustInt(row, "id"), sendID, err)
		}
	}
	counts := map[string]int{}
	for _, row := range remaining {
		if row.Kind != core.DeferredPerson {
			continue
		}
		n, err := previousDeferredUsesOnConn(ctx, c, row.PersonID, row.Identifier)
		if err != nil {
			return nil, err
		}
		counts[core.DeferredContactKey(row)] = int(min(n, int64(maxCount)))
	}
	return core.QualificationReminder(remaining, counts, ruleTranslator(tr)), nil
}

// maxCount bounds a count read from SQLite before it is turned into an int.
const maxCount = 1 << 30

// deferred is a row still owed, as the pure reminder reads it.
func (r deferredRow) deferred() core.DeferredQualification {
	out := core.DeferredQualification{Kind: r.typ, PersonID: r.personID, Identifier: r.identifier,
		Label: textValue(r.libelle), SendID: r.sendID}
	if r.slug != nil {
		out.Slug = *r.slug
	}
	return out
}

// SendCommitment says whether the pre-flight behind a send declared a commitment (`apres_envoi`): the answer then asks
// whether a follow-up is to be noted.
func (d *DB) SendCommitment(ctx context.Context, sendID int64) (bool, error) {
	var commitment bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT engagement FROM preflight WHERE envoi_id=? ORDER BY id DESC LIMIT 1", sendID)
		commitment = row != nil && rowString(row, "engagement") == "oui"
		return err
	})
	return commitment, err
}

// MarkOverrideApprovalUsed says whether an approval already authorized a switch of mark (`deja` of
// `surcharge_marque`): a switch is journaled on its send with the approval behind it.
func (d *DB) MarkOverrideApprovalUsed(ctx context.Context, approvalID int64) (bool, error) {
	if d.scopedClaims[approvalID] {
		return false, nil
	}
	used := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id FROM historique WHERE table_nom='envoi' AND champ='marque' AND parole_id=?",
			approvalID)
		used = row != nil
		return err
	})
	return used, err
}
