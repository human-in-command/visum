// The reservation, the release and the completion of a native mail write (ported from the transactions of `cmd_mail`
// and `_deposer_brouillon` in `assistant/services_mail.py`). A send is reserved in one BEGIN IMMEDIATE transaction
// before anything leaves: a real `envoi` row with neither a reference nor a status, and the pre-flight consumed. A
// draft consumes the pre-flight without any `envoi` row. ReleaseSend undoes a mail reservation.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

// MailSendReservation is one mail to reserve. MessageID and ProposalID are nil for a mail that answers none.
type MailSendReservation struct {
	Operation   string
	ProposalID  *int64
	MessageID   *int64
	ChannelID   int64
	AccountID   *int64
	SpaceID     *int64
	Mark        string
	RuleID      *int64
	ApprovalID  *int64
	Text        string
	Key         string
	PreflightID int64
	Now         string
	Translator  *core.Translator
}

// ReserveMailSend reserves a mail before its write and consumes the pre-flight. It answers the id of the send.
func (d *DB) ReserveMailSend(ctx context.Context, in MailSendReservation) (int64, error) {
	var sendID int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		sendID, err = d.insertOnConn(ctx, c, "envoi", "", 0, false,
			Field{"type", "mail"}, Field{"operation", in.Operation},
			Field{"proposition_id", nullInt64Ptr(in.ProposalID)}, Field{"message_id", nullInt64Ptr(in.MessageID)},
			Field{"canal_id", in.ChannelID}, Field{"compte_id", nullInt64Ptr(in.AccountID)},
			Field{"espace_id", nullInt64Ptr(in.SpaceID)}, Field{"ref_message", nil}, Field{"mode", "valide"},
			Field{"marque", in.Mark}, Field{"mandat_id", nil}, Field{"regle_mode_id", nullInt64Ptr(in.RuleID)},
			Field{"parole_id", nullInt64Ptr(in.ApprovalID)}, Field{"taille", utf8.RuneCountInString(in.Text)},
			Field{"http", nil}, Field{"le", in.Now}, Field{"simule", 0}, Field{"cle_mail", in.Key})
		if isConstraintFailure(err) {
			return core.MailUncertainReservationRefusal(in.Translator)
		}
		if err != nil {
			return err
		}
		return d.consumePreflight(ctx, c, in.PreflightID, core.SealText(in.Text), in.Now, sendID, in.Translator)
	})
	if err != nil {
		return 0, err
	}
	return sendID, nil
}

// ConsumeDraftPreflight uses the pre-flight once for a draft: no send row, as nothing leaves.
func (d *DB) ConsumeDraftPreflight(ctx context.Context, preflightID int64, messageID, proposalID *int64,
	text, now string,
	tr *core.Translator) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		if err := d.requireUnclaimedOnConn(ctx, c, preflightID, 0, messageID, proposalID, now); err != nil {
			return err
		}
		res, err := c.ExecContext(ctx, "UPDATE main.preflight SET etat='consomme', consomme_le=?, envoi_id=NULL WHERE id=? "+
			"AND etat='confirme' AND envoi_id IS NULL AND texte_sha256=? AND expire_le>?",
			now, preflightID, core.SealText(text), now)
		if err != nil {
			return fmt.Errorf("consume the pre-flight %s: %w", core.PreflightReference(preflightID), err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("count the consumed pre-flight %s: %w", core.PreflightReference(preflightID), err)
		}
		if n != 1 {
			return core.PreflightUsedAtReservation(preflightID, tr)
		}
		return nil
	})
}

// ReleaseDraftPreflight confirms again the pre-flight of a draft that could not be made. It runs even when the call
// was cancelled.
func (d *DB) ReleaseDraftPreflight(ctx context.Context, preflightID int64) error {
	ctx = context.WithoutCancel(ctx)
	return d.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE main.preflight SET etat='confirme', consomme_le=NULL "+
			"WHERE id=? AND envoi_id IS NULL", preflightID); err != nil {
			return fmt.Errorf("release the pre-flight %s: %w", core.PreflightReference(preflightID), err)
		}
		return nil
	})
}

// NoteMailDraft journals the draft a pre-flight was used for.
func (d *DB) NoteMailDraft(ctx context.Context, preflightID int64, draftRef, by string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		return d.historizeOnConn(ctx, c, "preflight", preflightID, "brouillon", nil, draftRef, by, 0)
	})
}

// MailCompletion is a mail that went out. ProposalID and MessageID are nil for a mail that answers none; MessageRef
// is "" and Status 0 when the provider gave none.
type MailCompletion struct {
	SendID      int64
	Operation   string
	ProposalID  *int64
	MessageID   *int64
	ChannelID   int64
	System      string
	MessageRef  string
	Status      int
	Refused     []string
	PreflightID int64
	By          string
	Now         string
	Translator  *core.Translator
}

// CompleteMailSend records a mail that went out, in one transaction. A status the provider did not give is stored as
// 202, so that the send is not read as uncertain.
func (d *DB) CompleteMailSend(ctx context.Context, in MailCompletion) (SendCompleted, error) {
	var out SendCompleted
	err := d.tx(ctx, func(c *sql.Conn) error {
		if err := d.completeMailRows(ctx, c, in, &out); err != nil {
			return err
		}
		if in.MessageRef != "" {
			if _, err := linkOnConn(ctx, c, "envoi", in.SendID, in.System, "message", in.MessageRef, ""); err != nil {
				return err
			}
		}
		if len(in.Refused) > 0 {
			if err := d.historizeOnConn(ctx, c, "envoi", in.SendID, "destinataires_refuses", nil,
				strings.Join(in.Refused, ", "), in.By, 0); err != nil {
				return err
			}
		}
		var err error
		out.Deferred, err = attachSendQualificationsOnConn(ctx, c, in.PreflightID, in.SendID, in.Now, in.Translator)
		return err
	})
	if err != nil {
		return SendCompleted{}, err
	}
	return out, nil
}

// completeMailRows gives the send its proof, marks its proposal sent, and settles the mail it answers: a reply, or
// the mail of a proposal, also closes the burst it covers.
func (d *DB) completeMailRows(ctx context.Context, c *sql.Conn, in MailCompletion, out *SendCompleted) error {
	status := in.Status
	if status == 0 {
		status = 202
	}
	var ref any
	if in.MessageRef != "" {
		ref = in.MessageRef
	}
	if _, err := c.ExecContext(ctx, "UPDATE main.envoi SET ref_message=?, http=?, le=? WHERE id=?",
		ref, status, in.Now, in.SendID); err != nil {
		return fmt.Errorf("complete send #%d: %w", in.SendID, err)
	}
	if in.ProposalID != nil {
		if _, err := d.updateTracedOnConn(ctx, c, "proposition", *in.ProposalID, in.By, 0,
			Field{Name: "action", Value: "envoye"}, Field{Name: "etat", Value: "envoyee"}); err != nil {
			return err
		}
	}
	if in.MessageID == nil {
		return nil
	}
	state, reason := core.MailStatusAfterSend(in.SendID, in.Operation, in.Refused, in.Translator)
	if err := d.AddStateOnConn(ctx, c, "message_statut", *in.MessageID, state, in.By, reason, 0, in.Now); err != nil {
		return err
	}
	if in.Operation != core.MailReply && in.ProposalID == nil {
		return nil
	}
	var err error
	out.ClosedIDs, err = d.closeSendBurst(ctx, c, burstOfSend{channelID: in.ChannelID, targetID: *in.MessageID,
		sendID: in.SendID, proposalID: in.ProposalID, sentAt: in.Now}, in.By, in.Now)
	return err
}

// NonOwnerPersons keeps the persons that are not the owner.
func (d *DB) NonOwnerPersons(ctx context.Context, ids []int64) ([]int64, error) {
	out := []int64{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for _, id := range ids {
			row, err := oneRow(ctx, c, "SELECT est_titulaire FROM personne WHERE id=?", id)
			if err != nil {
				return err
			}
			if row != nil && mustInt(row, "est_titulaire") == 0 {
				out = append(out, id)
			}
		}
		return nil
	})
	return out, err
}
