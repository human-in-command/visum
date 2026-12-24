// The native note and log writes (ported from the write half of `assistant/services_memoire.py`,
// issue #442): `note add`, `note remove` and `log add`. A note add closes the assistant note of the
// same attachment it replaces, in the same transaction; a note removal closes the note (nothing is
// deleted) and journals why. Every write runs in one BEGIN IMMEDIATE transaction.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// ErrNoteNotFound refuses a note id that is not there (`note remove`).
var ErrNoteNotFound = errors.New("note not found")

// NoteTargetNotFound is the refusal of a note add whose scope names an object that is not there: the
// stored table and the id the scope named.
type NoteTargetNotFound struct {
	Table string
	ID    int64
}

func (e *NoteTargetNotFound) Error() string {
	return fmt.Sprintf("%s #%d not found", e.Table, e.ID)
}

// NoteTarget answers whether the object a note scope names is there (`trouver` of `note ajouter`),
// before the text is read and the approval gated.
func (d *DB) NoteTarget(ctx context.Context, table string, id int64) (bool, error) {
	if err := checkIdentifier(table); err != nil {
		return false, err
	}
	found := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		query := fmt.Sprintf("SELECT id FROM %s WHERE id=?", table)
		if table == "sujet" { //nolint:misspell // stored table name, shared with Python
			query += d.namedTopic()
		}
		row, err := oneRow(ctx, c, query, id)
		if err != nil {
			return err
		}
		found = row != nil
		// the topics are not cut to a reach: a note on an unseen one would be written where the key cannot read it
		if found && table == "sujet" && d.reach != nil { //nolint:misspell // the stored table name is French
			row, err = oneRow(ctx, c, "SELECT 1 AS filed FROM temp.message WHERE sujet_id=?", id)
			found = row != nil
		}
		return err
	})
	if err != nil {
		return false, err
	}
	return found, nil
}

// NoteAddInput is one note to add (`note ajouter`): the scope as typed, the stripped text, the
// stored author ("" keeps the assistant), the provenance, and the approval the gate granted.
type NoteAddInput struct {
	On       string // the scope as typed, e.g. "person:3"
	Text     string // stripped: an empty text never reaches the store
	Author   string // "" keeps the stored default (assistant)
	Source   *string
	ParoleID int64
	By       string
	Now      string
}

// NoteAddResult is the note written, as the reference answers it.
type NoteAddResult struct {
	ID         int64
	On         string // the public scope word of the object, e.g. "person:3"
	ReplacesID *int64 // the previous assistant note of the attachment this one takes the place of
}

// NoteAdd adds one note (`note ajouter`): the scope is read, its object must be there, and an
// assistant note on an attachment closes the previous assistant note of that attachment (`resume_piece`)
// before the new row points at it through remplace_id.
func (d *DB) NoteAdd(ctx context.Context, in NoteAddInput) (NoteAddResult, error) {
	var out NoteAddResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		table, id, err := core.ParseScopeRef(in.On)
		if err != nil {
			return fmt.Errorf("%w: %s", ErrInvalidScope, in.On)
		}
		out.On = core.ScopeRef(table, id)
		target, err := oneRow(ctx, c, fmt.Sprintf("SELECT id FROM %s WHERE id=?", table), id)
		if err != nil {
			return err
		}
		if target == nil {
			return &NoteTargetNotFound{Table: table, ID: id}
		}
		var replaces *int64
		if table == "piece" && in.Author == "assistant" { //nolint:misspell // the stored table and author values are French, shared with Python
			previous, err := oneRow(ctx, c,
				"SELECT id FROM note WHERE objet_table='piece' AND objet_id=? AND auteur='assistant' "+
					"AND valide_au IS NULL ORDER BY id DESC LIMIT 1", id)
			if err != nil {
				return err
			}
			if previous != nil {
				previousID := mustInt(previous, "id")
				replaces = &previousID
			}
		}
		if replaces != nil {
			if err := d.CloseVersionOnConn(ctx, c, "note", *replaces, in.Now); err != nil {
				return err
			}
		}
		nid, err := d.insertTracedOnConn(ctx, c, "note", in.By, in.ParoleID, false,
			Field{Name: "objet_table", Value: table},
			Field{Name: "objet_id", Value: id},
			Field{Name: "texte", Value: in.Text},
			Field{Name: "auteur", Value: in.Author},
			Field{Name: "source", Value: optionalText(in.Source)},
			Field{Name: "parole_id", Value: nullInt64(in.ParoleID)},
			Field{Name: "valide_du", Value: in.Now},
			Field{Name: "remplace_id", Value: nullInt64(derefInt64(replaces))},
		)
		if err != nil {
			return err
		}
		out.ID = nid
		out.ReplacesID = replaces
		return nil
	})
	if err != nil {
		return NoteAddResult{}, err
	}
	return out, nil
}

// derefInt64 answers the value a nullable id points at, 0 for none (the depot writes a missing
// reference as NULL).
func derefInt64(id *int64) int64 {
	if id == nil {
		return 0
	}
	return *id
}

// NoteRef is one note as `note remove` reads it (`note retirer`): the object it is on, and whether it
// is already retired.
type NoteRef struct {
	ID          int64
	ObjectTable string
	ObjectID    int64
	ValidTo     *string
}

// NoteFind reads one note by its id (`note retirer`): ErrNoteNotFound when it is not there,
// `outside_reach` when its object is out of the reach of the key.
func (d *DB) NoteFind(ctx context.Context, id int64) (NoteRef, error) {
	var out NoteRef
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id, objet_table, objet_id, valide_au FROM note WHERE id=?", id)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrNoteNotFound, id)
		}
		out = NoteRef{ID: mustInt(row, "id"), ObjectTable: rowString(row, "objet_table"),
			ObjectID: mustInt(row, "objet_id"), ValidTo: textPtr(row, "valide_au")}
		return d.requireNoteObjectOnConn(ctx, c, out.ID, out.ObjectTable, out.ObjectID)
	})
	if err != nil {
		return NoteRef{}, err
	}
	return out, nil
}

// NoteRemoveInput closes one note (`note retirer`): the reason says why, the approval the gate granted.
type NoteRemoveInput struct {
	NoteID   int64
	Reason   string // the journal line says "(sans raison)" when it is empty
	By       string
	ParoleID int64
	Now      string
}

// NoteRemove closes one note and journals the removal (`note retirer`): nothing is deleted, the
// closing instant is valide_au, and the journal line says why it was retired.
func (d *DB) NoteRemove(ctx context.Context, in NoteRemoveInput) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		if err := d.CloseVersionOnConn(ctx, c, "note", in.NoteID, in.Now); err != nil {
			return err
		}
		// the reference journals the removal with its stored wording, French included
		return d.historizeOnConn(ctx, c, "note", in.NoteID, "retiree", "en cours", //nolint:misspell // stored journal values, shared with Python
			fmt.Sprintf("retirée : %s", noteRemoveReason(in.Reason)), in.By, in.ParoleID) //nolint:misspell // fr-data: the stored journal value is French, byte for byte
	})
}

// noteRemoveReason is the reason of the removal as the journal cites it: the given one, or the
// reference's parenthesised fallback.
func noteRemoveReason(reason string) string {
	if reason == "" {
		return "(sans raison)" //nolint:misspell // fr-data: stored journal value, shared with Python
	}
	return reason
}

// LogAddInput is one log entry to add (`journal ajouter`): the references are already resolved, the
// approval already granted, the instant already parsed ("" keeps the run instant).
type LogAddInput struct {
	Title     string // stripped: an empty title never reaches the store
	Type      string // "" keeps the stored default (operation)
	Text      *string
	PersonID  int64 // 0: none
	CaseID    int64 // 0: none
	TopicID   int64 // 0: none
	MessageID int64 // 0: none
	Ticket    *string
	At        string
	ParoleID  int64
	By        string
}

// LogAddResult is the entry written, as the reference answers it: its id and the stored instant.
type LogAddResult struct {
	ID int64
	At string // the stored `le`, UTC ISO
}

// LogAdd adds one entry to the log (`journal ajouter`): one insert, no history trace, the entry is
// its own record.
func (d *DB) LogAdd(ctx context.Context, in LogAddInput) (LogAddResult, error) {
	if in.Type == "" {
		in.Type = "operation" //nolint:misspell // stored default type, shared with Python
	}
	at := in.At
	if at == "" {
		at = d.nowISO()
	}
	var out LogAddResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		id, err := d.insertTracedOnConn(ctx, c, "journal", in.By, 0, false,
			Field{Name: "le", Value: at},
			Field{Name: "type", Value: in.Type},
			Field{Name: "titre", Value: in.Title},
			Field{Name: "texte", Value: optionalText(in.Text)},
			Field{Name: "personne_id", Value: nullInt64(in.PersonID)},
			Field{Name: "dossier_id", Value: nullInt64(in.CaseID)},
			Field{Name: "sujet_id", Value: nullInt64(in.TopicID)},
			Field{Name: "message_id", Value: nullInt64(in.MessageID)},
			Field{Name: "parole_id", Value: nullInt64(in.ParoleID)},
			Field{Name: "ticket", Value: optionalText(in.Ticket)},
		)
		if err != nil {
			return err
		}
		out = LogAddResult{ID: id, At: at}
		return nil
	})
	if err != nil {
		return LogAddResult{}, err
	}
	return out, nil
}

// MessageFind answers whether one message id is there (`trouver` on the message table): the id
// itself, or ErrMessageNotFound when it is not.
func (d *DB) MessageFind(ctx context.Context, id int64) (int64, error) {
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id FROM message WHERE id=?", id)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrMessageNotFound, id)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}
