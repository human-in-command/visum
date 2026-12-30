// The completion of a send that went out is one transaction: the send, its proposal, message, burst,
// journal and deferred qualifications move together or not at all.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

var ErrSendReservationGone = errors.New("the send reservation is gone")

// MessageID is nil for a first message: no message is marked sent, no burst closed. MessageRef "" and
// Status 0 (none from the connector) are stored NULL. MarkApprovalID is nil without a mark switch.
// HotMinutes: how many minutes a chat stays hot after a send.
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

// Deferred is nil when no qualification is still owed.
type SendCompleted struct {
	ClosedIDs []int64
	Deferred  *core.OwedQualifications
}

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
		if err := d.completeSendMark(ctx, c, in); err != nil {
			return err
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

func (d *DB) completeSendMark(ctx context.Context, c *sql.Conn, in SendCompletion) error {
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
	return nil
}

func updateReservedSend(ctx context.Context, c *sql.Conn, sendID int64, query string, args ...any) error {
	res, err := c.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("complete send #%d: %w", sendID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count the completed send #%d: %w", sendID, err)
	}
	if n == 0 {
		return fmt.Errorf("%w: #%d", ErrSendReservationGone, sendID)
	}
	return nil
}

func (d *DB) completeSendRows(ctx context.Context, c *sql.Conn, in SendCompletion) error {
	var ref, status any
	if in.MessageRef != "" {
		ref = in.MessageRef
	}
	if in.Status != 0 {
		status = in.Status
	}
	if err := updateReservedSend(ctx, c, in.SendID, "UPDATE main.envoi SET ref_message=?, http=?, le=? WHERE id=?",
		ref, status, in.Now, in.SendID); err != nil {
		return err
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

// Answers the end of the hot window, "" for a conversation that is not there or never hot.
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

// Answers nil when nothing is still owed; the counts of a contact include this send.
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

func (r deferredRow) deferred() core.DeferredQualification {
	out := core.DeferredQualification{Kind: r.typ, PersonID: r.personID, Identifier: r.identifier,
		Label: textValue(r.libelle), SendID: r.sendID}
	if r.slug != nil {
		out.Slug = *r.slug
	}
	return out
}

func (d *DB) SendCommitment(ctx context.Context, sendID int64) (bool, error) {
	var commitment bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT engagement FROM preflight WHERE envoi_id=? ORDER BY id DESC LIMIT 1", sendID)
		commitment = row != nil && rowString(row, "engagement") == "oui"
		return err
	})
	return commitment, err
}

// Says whether an approval already authorized a switch of mark, journaled on its send.
func (d *DB) MarkOverrideApprovalUsed(ctx context.Context, approvalID int64) (bool, error) {
	if d.callClaims[approvalID] {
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
