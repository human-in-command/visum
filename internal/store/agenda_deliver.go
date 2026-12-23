// The reservation and the completion of a real calendar write (ported from the two transactions of `_ecriture` and
// from `_maj_locale` of `assistant/services_agenda.py`). The reservation is one BEGIN IMMEDIATE transaction made before
// anything leaves: a real `envoi` row without a status, guarded by the partial unique index on its key, and the
// pre-flight consumed. A failure that proves nothing left is released by ReleaseSend. The completion records the proof
// and makes the local calendar follow at once, the next collection pass confirming it.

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

// AgendaReservation is one calendar write to reserve. EventID is nil for a creation. Operation is the operation asked
// for, Text the canonical text the pre-flight sealed.
type AgendaReservation struct {
	EventID     *int64
	ChannelID   int64
	AccountID   *int64
	SpaceID     *int64
	Operation   string
	Key         string
	Text        string
	Mode        core.SendMode
	AutoWay     bool
	ApprovalID  *int64
	PreflightID int64
	Now         string
	Location    *time.Location
	Translator  *core.Translator
}

// ReserveAgendaSend reserves a calendar write before it leaves, or refuses: an identical write still uncertain, or a
// pre-flight another write used.
func (d *DB) ReserveAgendaSend(ctx context.Context, in AgendaReservation) (int64, error) {
	way := "valide"
	if in.AutoWay {
		way = "auto"
	}
	var id int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		if in.AutoWay {
			if err = d.admitAutoSendOnConn(ctx, c, in.Mode.MandateID, "regles.mandat_inactif_agenda",
				in.Now, in.Location, in.Translator); err != nil {
				return err
			}
		}
		id, err = d.insertOnConn(ctx, c, "envoi", "", 0, false,
			Field{"type", "agenda"}, Field{"proposition_id", nil}, Field{"message_id", nil},
			Field{"canal_id", in.ChannelID}, Field{"compte_id", nullInt64Ptr(in.AccountID)},
			Field{"espace_id", nullInt64Ptr(in.SpaceID)}, Field{"ref_message", nil}, Field{"mode", way},
			Field{"marque", nil}, Field{"mandat_id", nullInt64Ptr(in.Mode.MandateID)},
			Field{"regle_mode_id", nullInt64Ptr(in.Mode.RuleID)}, Field{"parole_id", nullInt64Ptr(in.ApprovalID)},
			Field{"taille", utf8.RuneCountInString(in.Text)}, Field{"http", nil}, Field{"le", in.Now},
			Field{"simule", 0}, Field{"evenement_id", nullInt64Ptr(in.EventID)},
			Field{"operation", core.StoredCalendarOperation(in.Operation)}, Field{"cle_agenda", in.Key})
		if isConstraintFailure(err) {
			return core.NewRefusals(core.UncertainCalendarRefusal(core.StringParam("id", "?"), in.Operation, in.Translator))
		}
		if err != nil {
			return err
		}
		return d.consumePreflight(ctx, c, in.PreflightID, core.SealText(in.Text), in.Now, id, in.Translator)
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// AgendaCompletion is a calendar write that went out. EventID is nil for a creation; CreatedRef is the reference the
// connector gave ("" without), TargetRef the one of the event written to. ApprovalID is the approval given with the
// command, not the one behind a mandate.
type AgendaCompletion struct {
	SendID      int64
	PreflightID int64
	Operation   string
	EventID     *int64
	CreatedRef  string
	TargetRef   string
	Status      int
	Answer      string
	Fields      core.CalendarFields
	ApprovalID  int64
	By          string
	Now         string
	Translator  *core.Translator
}

// CompleteAgendaSend records a calendar write that went out, in one transaction, and answers the qualifications still
// owed (nil when none).
func (d *DB) CompleteAgendaSend(ctx context.Context, in AgendaCompletion) (*core.OwedQualifications, error) {
	var owed *core.OwedQualifications
	err := d.tx(ctx, func(c *sql.Conn) error {
		status := in.Status
		if status == 0 {
			status = 200
		}
		var created any
		if in.CreatedRef != "" {
			created = in.CreatedRef
		}
		if _, err := c.ExecContext(ctx, "UPDATE main.envoi SET http=?, le=?, ref_message=? WHERE id=?",
			status, in.Now, created, in.SendID); err != nil {
			return fmt.Errorf("complete send #%d: %w", in.SendID, err)
		}
		if err := d.followCalendarWriteOnConn(ctx, c, in); err != nil {
			return err
		}
		var err error
		owed, err = attachSendQualificationsOnConn(ctx, c, in.PreflightID, in.SendID, in.Now, in.Translator)
		return err
	})
	if err != nil {
		return nil, err
	}
	return owed, nil
}

// followCalendarWriteOnConn makes the local calendar follow the write (`_maj_locale`). The `agenda/ecrit:<ref>` cursor
// tells the collection the change it will see is ours.
func (d *DB) followCalendarWriteOnConn(ctx context.Context, c *sql.Conn, in AgendaCompletion) error {
	ref := in.CreatedRef
	if ref == "" {
		ref = in.TargetRef
	}
	if ref != "" {
		if err := setCursorOnConn(ctx, c, "agenda", "ecrit:"+ref, in.Now, 0, in.Now); err != nil {
			return err
		}
	}
	if in.EventID == nil {
		return nil
	}
	var changes []Field
	switch in.Operation {
	case core.CalendarReply:
		changes = []Field{{Name: "reponse_titulaire", Value: core.CalendarOwnerAnswer(in.Answer)}}
	case core.CalendarDelete:
		changes = []Field{{Name: "annule", Value: int64(1)}}
	case core.CalendarModify:
		for _, field := range []struct {
			name  string
			value *string
		}{{"sujet", in.Fields.Subject}, {"debut", in.Fields.Start}, {"fin", in.Fields.End},
			{"montre_comme", in.Fields.ShownAs}} {
			if field.value != nil {
				changes = append(changes, Field{Name: field.name, Value: *field.value})
			}
		}
	}
	if len(changes) > 0 {
		if _, err := d.updateOnConn(ctx, c, "evenement", *in.EventID, in.By, in.ApprovalID, changes...); err != nil {
			return err
		}
	}
	if in.Operation != core.CalendarDelete {
		return nil
	}
	if _, err := c.ExecContext(ctx, "UPDATE main.agenda_lien SET retire_le=? WHERE bloc_evenement_id=? AND retire_le IS NULL",
		in.Now, *in.EventID); err != nil {
		return fmt.Errorf("retire the links of the block #%d: %w", *in.EventID, err)
	}
	return nil
}
