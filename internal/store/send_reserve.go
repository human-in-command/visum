// The reservation of a send and its release (ported from `_reserver` and `_liberer` of `assistant/services_envoi.py`
// and from `consommer` and `liberer` of `assistant/services_preflight.py`). The reservation is one BEGIN IMMEDIATE
// transaction, made before anything leaves: a real `envoi` row with neither a reference nor a status, guarded by the
// partial unique index, the proposal created for a send by message, and the pre-flight consumed. Any refusal rolls the
// whole of it back. The release undoes it after a failure that proves nothing left.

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

// SendReservation is one send to reserve. ProposalID is nil for a send by message or a first message: a proposal is
// then created, judged automatic for CoveredBy (the reason, already in the owner's words). MessageID is nil for a first
// message, which answers none. Text is the text the pre-flight sealed, MarkedText the one that leaves. PreflightID is 0
// when no pre-flight is consumed. AutoWay controls the stored `envoi.mode`; CapCheck controls automatic-send cap
// enforcement (false when a validated proposal bypasses caps while keeping `AutoWay` unchanged).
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

// SendReserved is a reservation made: the send row, its proposal, and whether that proposal was created for it.
type SendReserved struct {
	SendID          int64
	ProposalID      int64
	ProposalCreated bool
}

// ReserveSend reserves a send before its write (`_reserver`), or refuses: a send already reserved for the proposal or
// the message, a message already answered, a pre-flight another write used.
func (d *DB) ReserveSend(ctx context.Context, in SendReservation) (SendReserved, error) {
	var out SendReserved
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		if in.ProposalID == nil {
			out.ProposalID, err = d.createSendProposal(ctx, c, in)
			out.ProposalCreated = true
		} else {
			out.ProposalID = *in.ProposalID
			err = d.refuseReservedProposal(ctx, c, out.ProposalID, in.Translator)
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

// createSendProposal refuses a message already sent or reserved, then records the proposal a send by message answers.
// A first message answers no message: its proposal is recorded without that check, as `envoyer` of
// `assistant/services_chat.py` does.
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

// refuseAnsweredMessage refuses a message that already has a real send, or that is already marked sent.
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

// refuseReservedProposal refuses a proposal that already has a real send, delivered or not.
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

// reservedSend is a stored send as the refusal names it.
func reservedSend(row map[string]any) core.ReservedSend {
	return core.ReservedSend{ID: strconv.FormatInt(mustInt(row, "id"), 10),
		Delivered: row["ref_message"] != nil || row["http"] != nil, At: rowString(row, "le")}
}

// insertSendReservation writes the send row, without a reference or a status yet. The partial unique index refuses a
// second real send of the proposal, as any constraint does in Python (`sqlite3.IntegrityError`).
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

// isConstraintFailure reports a write SQLite refused for a constraint (unique index, NOT NULL, foreign key).
func isConstraintFailure(err error) bool {
	var failure *sqlite.Error
	return errors.As(err, &failure) && failure.Code()&0xff == sqlite3.SQLITE_CONSTRAINT
}

// consumePreflight uses the pre-flight once, for this send (`consommer`): still confirmed, unused, sealed on this text
// and valid at now. Anything else refuses, and the reservation goes with it.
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

// ReleaseSend undoes a reservation after a failure that proves nothing left (`_liberer`): the pre-flight is confirmed
// again, then the send row goes, and the proposal created for it. It runs even when the call was cancelled.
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
