// Writing pre-flights (ported from `cmd_confirmer` and `cmd_annuler` of `assistant/services_preflight.py`): the stored
// facts a confirmation reads, the binding of the confirmed text, and the cancellation. One transaction for each write.
// Python journals neither of them in `historique`, and nor does this.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// PreflightFacts is a stored pre-flight as a write reads it. Mode and Context are the stored JSON, as written.
// ChannelType is "" when the channel is not in the database.
type PreflightFacts struct {
	ID             int64
	State          string
	ExpiresAt      string
	Action         string
	Commitment     string
	MailOperation  string
	MailRecipients string // stored JSON {to,cc,bcc}
	Mode           string
	Context        string
	ChannelType    string
	CreatedAt      string
	ChannelID      *int64
	SpaceID        *int64
	AccountID      *int64
	EventID        *int64 // the calendar event an agenda action is about
	MessageID      *int64 // the message a reply answers
	TopicID        *int64
	Recipients     string // the stored JSON list
	SeenMessages   string // the stored JSON list of the references already shown, "" when none
	ToReconfirm    bool
	TextSeal       string // the seal of the text last confirmed, "" when none
	ConfirmedText  string // the text last confirmed, as sealed, "" when none
	ConfirmedAt    string
	ConsumedAt     string
	Attachments    string // the stored images and files, "" when none
	SendID         *int64 // the send that consumed it, nil while none did
}

// PreflightFactsOf reads one pre-flight by its reference (`charger`). An unreadable or absent reference is
// ErrPreflightNotFound.
func (d *DB) PreflightFactsOf(ctx context.Context, reference string) (PreflightFacts, error) {
	id, err := core.ParsePreflightReference(reference)
	if err != nil {
		return PreflightFacts{}, fmt.Errorf("%w: %s", ErrPreflightNotFound, reference)
	}
	var facts PreflightFacts
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM preflight WHERE id=?", id)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: %s", ErrPreflightNotFound, reference)
		}
		facts = PreflightFacts{
			ID: mustInt(row, "id"), State: rowString(row, "etat"), ExpiresAt: rowString(row, "expire_le"),
			Action: rowString(row, "action"), Commitment: rowString(row, "engagement"),
			MailOperation: rowString(row, "mail_operation"), MailRecipients: rowString(row, "destinataires_mail"),
			Mode: rowString(row, "mode"), Context: rowString(row, "contexte"),
			CreatedAt: rowString(row, "cree_le"), ChannelID: intPtr(row, "canal_id"), SpaceID: intPtr(row, "espace_id"),
			AccountID: intPtr(row, "compte_id"), EventID: intPtr(row, "evenement_id"), MessageID: intPtr(row, "message_id"),
			TopicID: intPtr(row, "sujet_id"), Recipients: rowString(row, "destinataires"),
			SeenMessages: rowString(row, "messages_vus"), TextSeal: rowString(row, "texte_sha256"),
			ConfirmedText: rowString(row, "texte_confirme"), ConfirmedAt: rowString(row, "confirme_le"), ConsumedAt: rowString(row, "consomme_le"),
			Attachments: rowString(row, "pieces_jointes"), SendID: intPtr(row, "envoi_id"),
		}
		since, err := d.overSinceOnConn(ctx, c, facts.CreatedAt, facts.State, facts.SendID)
		if err != nil {
			return err
		}
		if since != "" { // read as over since the seal
			facts.ExpiresAt = since
		}
		reconfirm, _ := mapInt(row, "a_reconfirmer")
		facts.ToReconfirm = reconfirm != 0
		if channelID, ok := mapInt(row, "canal_id"); ok {
			channel, err := oneRow(ctx, c, "SELECT type FROM canal WHERE id=?", channelID)
			if err != nil {
				return err
			}
			if channel != nil {
				facts.ChannelType = rowString(channel, "type")
			}
		}
		return nil
	})
	if err != nil {
		return PreflightFacts{}, err
	}
	return facts, nil
}

// ActiveCommitmentMandate says whether an active mandate allows commitments (`engagement_du_mandat`): the mandate the
// mode names, when it is active, carries the field and serves the caller.
func (d *DB) ActiveCommitmentMandate(ctx context.Context, mandateID *int64) (bool, error) {
	if mandateID == nil {
		return false, nil
	}
	allowed := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		allowed, err = d.commitmentMandateOnConn(ctx, c, mandateID)
		return err
	})
	return allowed, err
}

// MessageSubjectOf reads the stored subject of one message, "" when absent.
func (d *DB) MessageSubjectOf(ctx context.Context, id int64) (string, error) {
	subject := ""
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT objet FROM message WHERE id=? AND "+unsealedMessageCondition("message"), id)
		if err != nil || row == nil {
			return err
		}
		subject = rowString(row, "objet")
		return nil
	})
	return subject, err
}

// PreflightBinding is what a confirmation writes: the text, its seal, the instant, the context as it is stored.
type PreflightBinding struct {
	ID             int64
	Text           string
	Seal           string
	Now            string
	Context        string
	ClearImages    bool
	SetAttachments bool
	Attachments    *string
	MailSubject    *string
	MailSeal       *string
}

// BindPreflight confirms a pre-flight that is open or confirmed and not reserved by a send, in one transaction, and
// says whether it did (`cmd_confirmer`). False: another call used it in the meantime, nothing was written.
func (d *DB) BindPreflight(ctx context.Context, in PreflightBinding) (bool, error) {
	done := false
	err := d.tx(ctx, func(c *sql.Conn) error {
		extra := ""
		args := []any{in.Seal, in.Text, in.Now, in.Context}
		switch {
		case in.ClearImages || (in.SetAttachments && in.Attachments == nil):
			extra += ", pieces_jointes=NULL"
		case in.SetAttachments && in.Attachments != nil:
			extra += ", pieces_jointes=?"
			args = append(args, *in.Attachments)
		}
		if in.MailSubject != nil {
			extra += ", objet_confirme=?"
			args = append(args, *in.MailSubject)
		}
		if in.MailSeal != nil {
			extra += ", mail_sha256=?"
			args = append(args, *in.MailSeal)
		}
		args = append(args, in.ID)
		res, err := c.ExecContext(ctx, "UPDATE main.preflight SET etat='confirme', texte_sha256=?, texte_confirme=?, confirme_le=?, "+
			"contexte=?, a_reconfirmer=0"+extra+" WHERE id=? AND etat IN ('ouvert','confirme') AND envoi_id IS NULL",
			args...)
		if err != nil {
			return fmt.Errorf("confirm pre-flight #%d: %w", in.ID, err)
		}
		n, err := res.RowsAffected()
		done = err == nil && n == 1
		return err
	})
	return done, err
}

// CancelPreflight cancels a pre-flight that is open or confirmed and not reserved by a send, in one transaction, and
// says whether it did (`cmd_annuler`).
func (d *DB) CancelPreflight(ctx context.Context, id int64) (bool, error) {
	done := false
	err := d.tx(ctx, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, "UPDATE main.preflight SET etat='annule' WHERE id=? AND etat IN ('ouvert','confirme') "+
			"AND envoi_id IS NULL", id)
		if err != nil {
			return fmt.Errorf("cancel pre-flight #%d: %w", id, err)
		}
		n, err := res.RowsAffected()
		done = err == nil && n == 1
		return err
	})
	return done, err
}
