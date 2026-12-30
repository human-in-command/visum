// The reservation is one BEGIN IMMEDIATE transaction made before anything leaves, guarded by the partial
// unique index; any refusal rolls all of it back. Released only after a failure proving nothing left.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/human-in-command/visum/internal/core"
)

// Nil ProposalID: one is created, automatic for CoveredBy. Nil MessageID: a first message. PreflightID 0: none.
// Text is what the pre-flight sealed, MarkedText what leaves. AutoWay sets `envoi.mode`; CapCheck is false
// when a validated proposal bypasses the automatic-send caps.
type SendReservation struct {
	ProposalID  *int64
	MessageID   *int64
	ChannelID   int64
	AccountID   *int64
	SpaceID     *int64
	Recipients  string
	Text        string
	MarkedText  string
	Mode        core.SendMode
	AutoWay     bool
	CapCheck    bool
	CoveredBy   string
	ApprovalID  *int64
	PreflightID int64
	Now         string
	Location    *time.Location
	Translator  *core.Translator
}

type SendReserved struct {
	SendID          int64
	ProposalID      int64
	ProposalCreated bool
}

func (d *DB) ReserveSend(ctx context.Context, in SendReservation) (SendReserved, error) {
	var out SendReserved
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		if in.ProposalID == nil {
			out.ProposalID, err = d.createSendProposal(ctx, c, in)
			out.ProposalCreated = true
		} else {
			out.ProposalID = *in.ProposalID
			if err = d.refuseReservedProposal(ctx, c, out.ProposalID, in.Translator); err == nil {
				err = refuseUnsendableProposal(ctx, c, in.ProposalID, in.Translator)
			}
		}
		if err != nil {
			return err
		}
		if in.CapCheck { // the send leaves on a mandate alone
			if err = d.admitAutoSendOnConn(ctx, c, in.Mode.MandateID, "regles.mandat_inactif",
				in.Now, in.Location, in.Translator); err != nil {
				return err
			}
		}
		if out.SendID, err = d.insertSendReservation(ctx, c, out.ProposalID, in); err != nil {
			return err
		}
		if in.PreflightID == 0 {
			return nil
		}
		return d.consumePreflight(ctx, c, in.PreflightID, core.SealText(in.Text), in.Now, out.SendID, in.Translator)
	})
	if err != nil {
		return SendReserved{}, err
	}
	return out, nil
}

// A first message answers no message: its proposal is recorded without the already-sent check.
func (d *DB) createSendProposal(ctx context.Context, c *sql.Conn, in SendReservation) (int64, error) {
	if in.MessageID != nil {
		if err := d.refuseAnsweredMessage(ctx, c, *in.MessageID, in.Translator); err != nil {
			return 0, err
		}
	}
	return d.insertOnConn(ctx, c, "proposition", "", 0, false,
		Field{"message_id", nullInt64Ptr(in.MessageID)}, Field{"canal_id", in.ChannelID},
		Field{"destinataires", in.Recipients}, Field{"texte", in.Text}, Field{"regle_mode_id", nullInt64Ptr(in.Mode.RuleID)},
		Field{"envoi_calcule", in.Mode.Send}, Field{"marque_calculee", in.Mode.Mark}, Field{"jugement_auto", "oui"},
		Field{"jugement_raison", in.CoveredBy}, Field{"action", "propose"}, Field{"etat", "ouverte"})
}

func (d *DB) refuseAnsweredMessage(ctx context.Context, c *sql.Conn, messageID int64, tr *core.Translator) error {
	existing, err := oneRow(ctx, c, guardAnsweredSendSQL, messageID)
	if err != nil {
		return err
	}
	if existing != nil {
		named, err := d.reservedSendOnConn(ctx, c, existing)
		if err != nil {
			return err
		}
		return core.ReservationRefusal(named, tr)
	}
	current, err := oneRow(ctx, c, guardAnsweredStatusSQL, messageID)
	if err != nil {
		return err
	}
	if current != nil && rowString(current, "statut") == "envoye" {
		return core.MessageAlreadySentAtReservation(tr)
	}
	return nil
}

// A real send blocks its proposal whether delivered or not.
func (d *DB) refuseReservedProposal(ctx context.Context, c *sql.Conn, proposalID int64, tr *core.Translator) error {
	existing, err := oneRow(ctx, c, guardReservedProposalSQL, proposalID)
	if err != nil || existing == nil {
		return err
	}
	named, err := d.reservedSendOnConn(ctx, c, existing)
	if err != nil {
		return err
	}
	return core.ReservationRefusal(named, tr)
}

func refuseUnsendableProposal(ctx context.Context, c *sql.Conn, proposalID *int64, tr *core.Translator) error {
	if proposalID == nil {
		return nil
	}
	row, err := oneRow(ctx, c, "SELECT p.etat, (SELECT r.reponse FROM main.reponse_titulaire r "+
		"WHERE r.proposition_id=p.id ORDER BY r.id DESC LIMIT 1) AS reponse FROM main.proposition p WHERE p.id=?", *proposalID)
	if err != nil {
		return err
	}
	if row == nil {
		return &core.AppError{Code: "proposition_introuvable",
			Reason: tr.T("msg.services_envoi.proposal_not_found", core.IntParam("id", *proposalID))}
	}
	state, answer := rowString(row, "etat"), rowString(row, "reponse")
	if !core.ProposalSendable(state, answer) {
		return core.ProposalNotSendable(*proposalID, state, answer, tr)
	}
	return nil
}

func reservedSend(row map[string]any) core.ReservedSend {
	return core.ReservedSend{ID: strconv.FormatInt(mustInt(row, "id"), 10),
		Delivered: row["ref_message"] != nil || row["http"] != nil, At: rowString(row, "le")}
}

// The partial unique index refuses a second real send of the proposal.
func (d *DB) insertSendReservation(ctx context.Context, c *sql.Conn, proposalID int64, in SendReservation) (int64, error) {
	way := "valide"
	if in.AutoWay {
		way = "auto"
	}
	id, err := d.insertOnConn(ctx, c, "envoi", "", 0, false,
		Field{"proposition_id", proposalID}, Field{"message_id", nullInt64Ptr(in.MessageID)}, Field{"canal_id", in.ChannelID},
		Field{"compte_id", nullInt64Ptr(in.AccountID)}, Field{"espace_id", nullInt64Ptr(in.SpaceID)},
		Field{"ref_message", nil}, Field{"mode", way}, Field{"marque", in.Mode.Mark},
		Field{"mandat_id", nullInt64Ptr(in.Mode.MandateID)}, Field{"regle_mode_id", nullInt64Ptr(in.Mode.RuleID)},
		Field{"parole_id", nullInt64Ptr(in.ApprovalID)}, Field{"taille", utf8.RuneCountInString(in.MarkedText)},
		Field{"http", nil}, Field{"le", in.Now}, Field{"simule", 0})
	if isConstraintFailure(err) {
		return 0, core.ReservationRefusal(core.ReservedSend{ID: "?"}, in.Translator)
	}
	return id, err
}

func isConstraintFailure(err error) bool {
	var failure *sqlite.Error
	return errors.As(err, &failure) && failure.Code()&0xff == sqlite3.SQLITE_CONSTRAINT
}

// One use only: still confirmed, unused, sealed on this text and valid at now, else the reservation
// goes with it.
func (d *DB) consumePreflight(ctx context.Context, c *sql.Conn, preflightID int64, textSeal, now string, sendID int64,
	tr *core.Translator) error {
	if err := d.requireUnclaimedOnConn(ctx, c, preflightID, sendID, nil, nil, now); err != nil {
		return err
	}
	res, err := c.ExecContext(ctx, "UPDATE main.preflight SET etat='consomme', consomme_le=?, envoi_id=? WHERE id=? "+
		"AND etat='confirme' AND envoi_id IS NULL AND texte_sha256=? AND expire_le>?",
		now, sendID, preflightID, textSeal, now)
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
}

// Only for a failure that proves nothing left. It runs even when the call was cancelled.
func (d *DB) ReleaseSend(ctx context.Context, sendID int64, createdProposal *int64) error {
	ctx = context.WithoutCancel(ctx)
	return d.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE main.preflight SET etat='confirme', envoi_id=NULL, consomme_le=NULL "+
			"WHERE envoi_id=?", sendID); err != nil {
			return fmt.Errorf("release the pre-flight of send #%d: %w", sendID, err)
		}
		if _, err := c.ExecContext(ctx, "DELETE FROM main.envoi WHERE id=?", sendID); err != nil {
			return fmt.Errorf("release send #%d: %w", sendID, err)
		}
		if createdProposal == nil {
			return nil
		}
		if _, err := c.ExecContext(ctx, "DELETE FROM main.proposition WHERE id=?", *createdProposal); err != nil {
			return fmt.Errorf("drop the proposal #%d of send #%d: %w", *createdProposal, sendID, err)
		}
		return nil
	})
}
