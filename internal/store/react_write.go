// The reaction is reserved (send row, pre-flight consumed) in one BEGIN IMMEDIATE transaction before anything
// leaves; only a failure that proves nothing left releases it.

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

// ApprovalID is the owner's given approval, or else the one behind the mandate. PreflightID is 0 when no
// pre-flight is consumed.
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

// It reserves no proposal: a reaction answers a message and posts none.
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

// Only after a failure that proves nothing left. It runs even when the call was cancelled.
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

// The result is nil when nothing is still owed.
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
