// The reservation, release and completion of a reaction (ported from the second half of `cmd_reagir` of
// `assistant/services_reaction.py`, with `consommer` and `liberer` of `assistant/services_preflight.py` and
// `attacher_envoi` of `assistant/services_qualification.py`). The reservation is one BEGIN IMMEDIATE transaction made
// before anything leaves: a real `envoi` row of type reaction with neither a posted reference nor a status, and the
// pre-flight consumed. The release undoes it after a failure that proves nothing left. The completion is one
// transaction: the row gets its status, the reaction is journaled in history, and what the pre-flight put off is tied
// to the send.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

// ReactionReservation is one reaction to reserve. ApprovalID is the approval the reaction rests on (`parole_trace`):
// the owner's given one, or else the one behind the mandate. PreflightID is 0 when no pre-flight is consumed.
type ReactionReservation struct {
	MessageID   int64
	ChannelID   int64
	AccountID   *int64
	SpaceID     *int64
	Reaction    string
	Remove      bool
	AutoWay     bool
	MandateID   *int64
	RuleID      *int64
	ApprovalID  *int64
	PreflightID int64
	Now         string
	Location    *time.Location
	Translator  *core.Translator
}

// ReserveReaction reserves a reaction before its write (`cmd_reagir`): the send row, then the pre-flight consumed on
// the sealed reaction. Any refusal rolls the whole of it back.
func (d *DB) ReserveReaction(ctx context.Context, in ReactionReservation) (int64, error) {
	var sendID int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		if in.AutoWay {
			if err = d.admitAutoSendOnConn(ctx, c, in.MandateID, "regles.mandat_inactif_reaction",
				in.Now, in.Location, in.Translator); err != nil {
				return err
			}
		}
		sendID, err = d.insertReactionReservation(ctx, c, in)
		if err != nil {
			return err
		}
		if in.PreflightID == 0 {
			return nil
		}
		seal := core.SealText(core.SealedReactionText(in.Reaction, in.Remove))
		return d.consumePreflight(ctx, c, in.PreflightID, seal, in.Now, sendID, in.Translator)
	})
	if err != nil {
		return 0, err
	}
	return sendID, nil
}

// insertReactionReservation writes the reaction row, without a status yet. It reserves no proposal: a reaction
// answers a message and posts none.
func (d *DB) insertReactionReservation(ctx context.Context, c *sql.Conn, in ReactionReservation) (int64, error) {
	way := "valide"
	if in.AutoWay {
		way = "auto"
	}
	return d.insertOnConn(ctx, c, "envoi", "", 0, false,
		Field{"type", "reaction"}, Field{"proposition_id", nil}, Field{"message_id", in.MessageID},
		Field{"canal_id", in.ChannelID}, Field{"compte_id", nullInt64Ptr(in.AccountID)},
		Field{"espace_id", nullInt64Ptr(in.SpaceID)}, Field{"ref_message", nil}, Field{"mode", way},
		Field{"marque", nil}, Field{"mandat_id", nullInt64Ptr(in.MandateID)},
		Field{"regle_mode_id", nullInt64Ptr(in.RuleID)}, Field{"parole_id", nullInt64Ptr(in.ApprovalID)},
		Field{"taille", utf8.RuneCountInString(in.Reaction)}, Field{"http", nil}, Field{"le", in.Now},
		Field{"simule", 0})
}

// ReleaseReaction undoes a reservation after a failure that proves nothing left: the pre-flight is confirmed again,
// then the reaction row goes. It runs even when the call was cancelled.
func (d *DB) ReleaseReaction(ctx context.Context, sendID int64) error {
	ctx = context.WithoutCancel(ctx)
	return d.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE main.preflight SET etat='confirme', envoi_id=NULL, consomme_le=NULL "+
			"WHERE envoi_id=?", sendID); err != nil {
			return fmt.Errorf("release the pre-flight of reaction #%d: %w", sendID, err)
		}
		if _, err := c.ExecContext(ctx, "DELETE FROM main.envoi WHERE id=?", sendID); err != nil {
			return fmt.Errorf("release reaction #%d: %w", sendID, err)
		}
		return nil
	})
}

// ReactionCompletion is a reaction that went out. Status is the HTTP status the connector answered, 0 when it gave
// none: 204 is then stored. ApprovalID is the owner's given approval behind the history line, 0 when there is none.
type ReactionCompletion struct {
	SendID      int64
	Status      int
	Reaction    string
	Remove      bool
	ApprovalID  int64
	PreflightID int64
	By          string
	Now         string
	Translator  *core.Translator
}

// CompleteReaction records a reaction that went out, in one transaction, and answers what the pre-flight put off and
// is still owed (nil when nothing is).
func (d *DB) CompleteReaction(ctx context.Context, in ReactionCompletion) (*core.OwedQualifications, error) {
	var deferred *core.OwedQualifications
	err := d.tx(ctx, func(c *sql.Conn) error {
		status := in.Status
		if status == 0 {
			status = 204
		}
		if _, err := c.ExecContext(ctx, "UPDATE main.envoi SET http=?, le=? WHERE id=?", status, in.Now, in.SendID); err != nil {
			return fmt.Errorf("complete reaction #%d: %w", in.SendID, err)
		}
		var before, after any
		if in.Remove {
			before = in.Reaction
		} else {
			after = in.Reaction
		}
		if err := d.historizeOnConn(ctx, c, "envoi", in.SendID, "reaction", before, after, in.By,
			in.ApprovalID); err != nil {
			return err
		}
		var err error
		deferred, err = attachSendQualificationsOnConn(ctx, c, in.PreflightID, in.SendID, in.Now, in.Translator)
		return err
	})
	if err != nil {
		return nil, err
	}
	return deferred, nil
}
