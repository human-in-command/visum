// Read-only SQLite helpers for `mail create`, `mail reply`, and `mail forward` (`assistant/services_mail.py`
// and `assistant/services_envoi.py`): channel, message, proposal, send mode, read-only approval check, pre-flight
// binding loader, and delivery conflict checks. All reads here leave SQLite unchanged.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// MailProposalRow holds a proposal row, its latest owner answer, its channel type, and its linked approval.
type MailProposalRow struct {
	ID            int64
	MessageID     *int64
	ChannelID     *int64
	ChannelType   string
	Text          string
	State         string
	Answer        *string
	ValidatedText string
	Approval      *ApprovalRecord
}

// MailPreflightRecord holds a stored pre-flight row for mail write verification.
type MailPreflightRecord struct {
	Sealed       core.SealedPreflight
	Confirmed    core.ConfirmedMail
	Facts        PreflightFacts
	CreatedAt    string
	ToReconfirm  bool
	SeenMessages []string
	TopicID      *int64
	Mode         core.SendMode
}

// FindNewMailChannel returns the pseudo `conversation_mail` channel `mail-nouveau` without creating it
// (`canal_nouveau(con, creer=False, ...)`).
func (d *DB) FindNewMailChannel(ctx context.Context, system string, accountID *int64) (*PreflightChannelFull, error) {
	var out *PreflightChannelFull
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var row map[string]any
		var qerr error
		if accountID != nil {
			row, qerr = oneRow(ctx, c, "SELECT * FROM canal WHERE systeme=? AND compte_id=? AND ref_externe=?",
				system, *accountID, core.NewMailChannelRef)
		} else {
			row, qerr = oneRow(ctx, c, "SELECT * FROM canal WHERE systeme=? AND ref_externe=? ORDER BY id LIMIT 1",
				system, core.NewMailChannelRef)
		}
		if qerr != nil || row == nil {
			return qerr
		}
		out = channelFullFromRow(row)
		return nil
	})
	return out, err
}

// MailMessageForWrite loads an email message, its channel, and its unread attachment count (`_message` + `nb_pieces_non_lues`).
func (d *DB) MailMessageForWrite(ctx context.Context, id int64, tr *core.Translator) (*PreflightMessageRow, *PreflightChannelFull, int, error) {
	var msg *PreflightMessageRow
	var ch *PreflightChannelFull
	var unread int
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, readableMessageByIDSQL(), id)
		if err != nil {
			return err
		}
		if row == nil {
			return &core.AppError{
				Code:   "message_introuvable",
				Reason: tr.T("msg.services_envoi.message_not_found", core.IntParam("id", id)),
			}
		}
		msg = &PreflightMessageRow{
			ID: mustInt(row, "id"), ChannelID: mustInt(row, "canal_id"), RefMessage: rowString(row, "ref_message"),
			InternetMessageID: rowString(row, "internet_message_id"),
			AuthorPersonID:    intPtr(row, "auteur_personne_id"), AuthorMail: rowString(row, "auteur_mail"),
			Subject: rowString(row, "objet"), FromOwner: mustInt(row, "de_titulaire") != 0,
			Sender: textPtr(row, "emetteur"), ReceivedAt: rowString(row, "recu_le"),
			Status: rowString(row, "statut"), TopicID: intPtr(row, "sujet_id"),
			TopicSource: rowString(row, "sujet_source"), CaseID: intPtr(row, "dossier_id"), Raw: row,
		}
		chRow, err := oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", msg.ChannelID)
		if err != nil {
			return err
		}
		if chRow != nil {
			ch = channelFullFromRow(chRow)
		}
		hasPieces := mustInt(row, "a_pieces") != 0
		if hasPieces {
			pieceRows, err := rowMap(ctx, c, "SELECT lue_le FROM piece WHERE message_id=?", id)
			if err != nil {
				return err
			}
			times := make([]*string, len(pieceRows))
			for i, pr := range pieceRows {
				times[i] = textPtr(pr, "lue_le")
			}
			unread = core.MailUnreadAttachments(true, times)
		}
		return nil
	})
	return msg, ch, unread, err
}

// MailProposalForWrite loads a proposal, its latest `reponse_titulaire`, its channel type, and its approval (`_proposition`).
func (d *DB) MailProposalForWrite(ctx context.Context, id int64, tr *core.Translator) (*MailProposalRow, error) {
	var out *MailProposalRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM proposition WHERE id=?", id)
		if err != nil {
			return err
		}
		if row == nil {
			return &core.AppError{
				Code:   "proposition_introuvable",
				Reason: tr.T("msg.services_envoi.proposal_not_found", core.IntParam("id", id)),
			}
		}
		out = &MailProposalRow{
			ID: mustInt(row, "id"), MessageID: intPtr(row, "message_id"),
			ChannelID: intPtr(row, "canal_id"), Text: rowString(row, "texte"), State: rowString(row, "etat"),
		}
		return loadProposalDetailsOnConn(ctx, c, out)
	})
	return out, err
}

func loadProposalDetailsOnConn(ctx context.Context, c *sql.Conn, out *MailProposalRow) error {
	if out.ChannelID != nil {
		ch, err := oneRow(ctx, c, "SELECT type FROM canal WHERE id=?", *out.ChannelID)
		if err != nil {
			return err
		}
		if ch != nil {
			out.ChannelType = rowString(ch, "type")
		}
	}
	ans, err := oneRow(ctx, c, "SELECT * FROM reponse_titulaire WHERE proposition_id=? ORDER BY id DESC LIMIT 1", out.ID)
	if err != nil {
		return err
	}
	validated := out.Text
	if ans != nil {
		out.Answer = textPtr(ans, "reponse")
		if final := rowString(ans, "texte_final"); final != "" {
			validated = final
		}
		if pid, ok := mapInt(ans, "parole_id"); ok && pid != 0 {
			pr, err := oneRow(ctx, c, "SELECT * FROM parole WHERE id=?", pid)
			if err != nil {
				return err
			}
			if pr != nil {
				rec := approvalFromRow(pr)
				out.Approval = &rec
			}
		}
	}
	out.ValidatedText = core.StripSpaces(validated)
	return nil
}

// MailSendMode resolves `mode_mail` and `engagement_du_mandat` without modifying the database.
func (d *DB) MailSendMode(ctx context.Context, channelID int64, channelType string, msg *PreflightMessageRow,
	personIDs []int64, now, defaultMark string) (core.SendMode, bool, error) {
	rules, err := d.sendRules(ctx, now)
	if err != nil {
		return core.SendMode{}, false, err
	}
	var nonOwnerIDs []int64
	var inter, held []core.SendInterlocutor
	err = d.readConn(ctx, func(c *sql.Conn) error {
		for _, pid := range personIDs {
			row, err := oneRow(ctx, c, "SELECT est_titulaire FROM personne WHERE id=?", pid)
			if err != nil {
				return err
			}
			if row != nil && mustInt(row, "est_titulaire") == 0 {
				nonOwnerIDs = append(nonOwnerIDs, pid)
			}
		}
		if inter, err = interlocutorsOf(ctx, c, nonOwnerIDs); err != nil {
			return err
		}
		held, err = d.interlocutorsHeldOnConn(ctx, c, nonOwnerIDs)
		return err
	})
	if err != nil {
		return core.SendMode{}, false, err
	}
	var topicID *int64
	if msg != nil && msg.TopicSource == "explicite" {
		topicID = msg.TopicID
	}
	cid := channelID
	ctype := channelType
	sendCtx := core.SendContext{ChannelID: &cid, ChannelType: &ctype, TopicID: topicID, Interlocutors: inter}
	mode := core.ResolveSendMode(rules, sendCtx, defaultMark)
	if held != nil {
		sendCtx.Interlocutors = held
		mode = core.HeldByUnseen(mode, core.ResolveSendMode(rules, sendCtx, defaultMark))
	}
	commitMandate := false
	if mode.Send != core.SendNever {
		commitMandate, err = d.ActiveCommitmentMandate(ctx, mode.CommitmentMandateID)
		if err != nil {
			return core.SendMode{}, false, err
		}
	}
	return mode, commitMandate, nil
}

// CheckNotesApprovalReadOnly verifies a `notes` approval without inserting into `parole` (`controler_notes(stocker=False)`).
func (d *DB) CheckNotesApprovalReadOnly(ctx context.Context, notesID string, tr *core.Translator) (ApprovalRecord, error) {
	var record ApprovalRecord
	err := d.readConn(ctx, func(c *sql.Conn) error {
		message, check, err := d.notesCheckOnConn(ctx, c, notesID, d.nowISO(), tr)
		if err != nil {
			return err
		}
		msgID := mustInt(message, "id")
		existing, err := oneRow(ctx, c, "SELECT * FROM parole WHERE canal_fil=0 AND canal_msg=?", msgID)
		if err != nil {
			return err
		}
		if existing != nil && rowString(existing, "statut_verif") == core.ApprovalStatusVerified &&
			rowString(existing, "source") == core.ApprovalSourceNotes {
			record = approvalFromRow(existing)
			return nil
		}
		author := core.ApprovalAuthorNotes
		saidAt := textPtr(message, "recu_le")
		quote := check.Quote
		extRef := textPtr(message, "ref_message")
		record = ApprovalRecord{
			Thread:      0,
			Message:     msgID,
			Author:      &author,
			SaidAt:      saidAt,
			Citation:    &quote,
			CheckStatus: core.ApprovalStatusVerified,
			Source:      core.ApprovalSourceNotes,
			ExternalRef: extRef,
		}
		return nil
	})
	return record, err
}

// ApprovalByThreadMsg reads a cached `parole` row for `(canal_fil, canal_msg)` when present.
func (d *DB) ApprovalByThreadMsg(ctx context.Context, thread, message int64) (*ApprovalRecord, error) {
	var out *ApprovalRecord
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM parole WHERE canal_fil=? AND canal_msg=?", thread, message)
		if err != nil || row == nil {
			return err
		}
		rec := approvalFromRow(row)
		out = &rec
		return nil
	})
	return out, err
}

// ApprovalUsedForMail reports whether a `parole.id` already authorized another proposal, mail or gated write
// (`parole_deja_utilisee`, #742).
func (d *DB) ApprovalUsedForMail(ctx context.Context, paroleID int64, proposalID *int64) (bool, error) {
	if paroleID == 0 || d.scopedClaims[paroleID] {
		return false, nil
	}
	used := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		claimed, err := approvalClaimedOnConn(ctx, c, paroleID)
		if err != nil || claimed {
			used = claimed
			return err
		}
		var row map[string]any
		if proposalID != nil {
			row, err = oneRow(ctx, c, "SELECT id FROM main.reponse_titulaire WHERE parole_id=? AND proposition_id IS NOT ?",
				paroleID, *proposalID)
		} else {
			row, err = oneRow(ctx, c, "SELECT id FROM main.reponse_titulaire WHERE parole_id=? AND proposition_id IS NOT NULL",
				paroleID)
		}
		if err != nil {
			return err
		}
		if row != nil {
			used = true
			return nil
		}
		row, err = oneRow(ctx, c, guardApprovalSQL, paroleID)
		if err != nil {
			return err
		}
		used = row != nil
		return nil
	})
	return used, err
}

// MailPreflightByRef loads a pre-flight row for mail verification (`sp.charger` + `_liaison_pf`), returning nil when absent
// or unreadable.
func (d *DB) MailPreflightByRef(ctx context.Context, reference string) (*MailPreflightRecord, error) {
	if strings.TrimSpace(reference) == "" {
		return nil, nil
	}
	id, err := core.ParsePreflightReference(reference)
	if err != nil {
		return nil, nil //nolint:nilerr // unreadable reference yields missing pre-flight refusal matching sp.charger
	}
	var out *MailPreflightRecord
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM preflight WHERE id=?", id)
		if err != nil || row == nil {
			return err
		}
		record := mailPreflightRecordFromRow(row)
		since, err := d.overSinceOnConn(ctx, c, rowString(row, "cree_le"), record.Sealed.State, record.Sealed.SendID)
		if errors.Is(err, ErrPreflightNotFound) {
			return nil // as a reference that names none
		}
		if since != "" { // read as over since the seal
			record.Sealed.ExpiresAt = since
		}
		out = record
		return err
	})
	return out, err
}

func mailPreflightRecordFromRow(row map[string]any) *MailPreflightRecord {
	rec := &MailPreflightRecord{
		Sealed: core.SealedPreflight{
			ID: mustInt(row, "id"), State: rowString(row, "etat"), ExpiresAt: rowString(row, "expire_le"),
			Action: rowString(row, "action"), ChannelID: mustInt(row, "canal_id"),
			SpaceID: intPtr(row, "espace_id"), AccountID: intPtr(row, "compte_id"),
			EventID: intPtr(row, "evenement_id"), MessageID: intPtr(row, "message_id"),
			SendID: intPtr(row, "envoi_id"), Commitment: rowString(row, "engagement"),
			TextSeal: rowString(row, "texte_sha256"),
		},
		Confirmed: core.ConfirmedMail{
			MailContent: core.MailContent{Operation: rowString(row, "mail_operation"), Subject: rowString(row, "objet_confirme")},
			Seal:        rowString(row, "mail_sha256"),
		},
		Facts: PreflightFacts{
			ID: mustInt(row, "id"), State: rowString(row, "etat"), ExpiresAt: rowString(row, "expire_le"),
			Action: rowString(row, "action"), Commitment: rowString(row, "engagement"),
			MailOperation: rowString(row, "mail_operation"), MailRecipients: rowString(row, "destinataires_mail"),
			Mode: rowString(row, "mode"), Context: rowString(row, "contexte"), CreatedAt: rowString(row, "cree_le"),
			ChannelID: intPtr(row, "canal_id"), MessageID: intPtr(row, "message_id"), TopicID: intPtr(row, "sujet_id"),
			Recipients: rowString(row, "destinataires"), SeenMessages: rowString(row, "messages_vus"),
			TextSeal: rowString(row, "texte_sha256"),
		},
		CreatedAt: rowString(row, "cree_le"), ToReconfirm: mustInt(row, "a_reconfirmer") != 0,
		SeenMessages: ParseShownRefs(rowString(row, "messages_vus")), TopicID: intPtr(row, "sujet_id"),
	}
	decodeMailPreflightJSON(row, rec)
	return rec
}

func decodeMailPreflightJSON(row map[string]any, rec *MailPreflightRecord) {
	if rawRecip := rowString(row, "destinataires_mail"); rawRecip != "" {
		if parsed, ok := core.ParseMailRecipientsJSON(rawRecip); ok {
			rec.Confirmed.Recipients = parsed
		}
	}
	if rawFiles := rowString(row, "pieces_jointes"); rawFiles != "" {
		if parsed, ok := core.ParseMailFilesJSON(rawFiles); ok {
			rec.Confirmed.Files = parsed
		}
	}
	if rawPFRecip := rowString(row, "destinataires"); rawPFRecip != "" {
		var list []struct {
			PersonID *int64 `json:"personne_id"`
			Name     string `json:"nom"`
		}
		if json.Unmarshal([]byte(rawPFRecip), &list) == nil {
			for _, item := range list {
				rec.Sealed.Recipients = append(rec.Sealed.Recipients, core.PreflightRecipient{
					PersonID: item.PersonID, Name: item.Name,
				})
			}
		}
	}
	if rawMode := rowString(row, "mode"); rawMode != "" {
		_ = json.Unmarshal([]byte(rawMode), &rec.Mode)
	}
}

// MailDeliveryConflict looks up any uncertain (`http IS NULL`) or already-sent (`http IS NOT NULL`) real delivery
// sharing `cle_mail`.
func (d *DB) MailDeliveryConflict(ctx context.Context, key string) (uncertainID, sentID *int64, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			guardUncertainMailSQL, key)
		if err != nil {
			return err
		}
		if row != nil {
			uncertainID = intPtr(row, "id")
			shown, err := d.sendShownOnConn(ctx, c, *uncertainID)
			if err != nil {
				return err
			}
			if !shown {
				uncertainID = new(int64) // it still blocks, unnamed
			}
		}
		row, err = oneRow(ctx, c,
			guardSentMailSQL, key)
		if err != nil {
			return err
		}
		if row != nil {
			shown, err := d.sendShownOnConn(ctx, c, mustInt(row, "id"))
			if err != nil {
				return err
			}
			if shown {
				sentID = intPtr(row, "id")
			}
		}
		return nil
	})
	return uncertainID, sentID, err
}

// IsMailApprovalRefusal reports a refusal returned by `CheckNotesApprovalReadOnly`.
func IsMailApprovalRefusal(err error) bool {
	var refusals *core.RefusalsError
	return errors.As(err, &refusals)
}
