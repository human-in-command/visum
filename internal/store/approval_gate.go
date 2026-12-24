// The storage side of the owner's approval (ported from `assistant/paroles.py`): recording a declared approval,
// checking an approval of the owner's notes chat against the stored messages, and reading one approval back.
// The decisions are the pure core's (`core.VerifyNotesApproval`, `core.NotesApprovalRefusal`); this file runs the
// SQL around them, each operation in its own BEGIN IMMEDIATE transaction.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

// sqlDeclareApproval records a declared approval in one statement, so two concurrent declarations never get the
// same `canal_msg` (`paroles.SQL_DECLARER`).
const sqlDeclareApproval = "INSERT INTO parole (canal_fil, canal_msg, citation, statut_verif, source) " +
	"SELECT ?, COALESCE(MAX(canal_msg), 0) + 1, ?, 'non_verifiee', ? FROM parole WHERE canal_fil=?"

// ApprovalRecord is one stored approval row.
type ApprovalRecord struct {
	ID          int64
	CreatedAt   string
	Thread      int64
	Message     int64
	Author      *string
	SaidAt      *string
	Citation    *string
	CheckStatus string
	VerifiedAt  *string
	Source      string
	ExternalRef *string
}

// Row is the approval as the pure readings take it.
func (r ApprovalRecord) Row() core.ApprovalRow {
	return core.ApprovalRow{Thread: r.Thread, Message: r.Message, Source: r.Source, Citation: r.Citation,
		ExternalRef: r.ExternalRef, SaidAt: r.SaidAt}
}

// approvalFromRow maps one parole row.
func approvalFromRow(row map[string]any) ApprovalRecord {
	return ApprovalRecord{
		ID: mustInt(row, "id"), CreatedAt: rowString(row, "cree_le"), Thread: mustInt(row, "canal_fil"), Message: mustInt(row, "canal_msg"),
		Author: textPtr(row, "auteur"), SaidAt: textPtr(row, "dite_le"), Citation: textPtr(row, "citation"),
		CheckStatus: rowString(row, "statut_verif"), VerifiedAt: textPtr(row, "verifiee_le"),
		Source: rowString(row, "source"), ExternalRef: textPtr(row, "ref_externe"),
	}
}

// DeclareApproval records an approval declared by the agent (`[approval] verify = none`): the text as given, not
// verified, one row per declaration (`paroles.declarer`). The text was checked non-blank by the core.
func (d *DB) DeclareApproval(ctx context.Context, text string) (int64, error) {
	var id int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		if err := d.requireDesignatedOnConn(ctx, c, core.ApprovalDeclare, text); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, sqlDeclareApproval, core.ApprovalThreadDeclared, text,
			core.ApprovalSourceDeclared, core.ApprovalThreadDeclared); err != nil {
			return fmt.Errorf("record the declared approval: %w", err)
		}
		if err := c.QueryRowContext(ctx, "SELECT last_insert_rowid()").Scan(&id); err != nil {
			return fmt.Errorf("read the id of the declared approval: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// ApprovalByID reads one stored approval; false when it is not there.
func (d *DB) ApprovalByID(ctx context.Context, id int64) (ApprovalRecord, bool, error) {
	var record ApprovalRecord
	found := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM parole WHERE id=?", id)
		if err != nil || row == nil {
			return err
		}
		record, found = approvalFromRow(row), true
		return nil
	})
	return record, found, err
}

// notesMessageOnConn finds the message a `notes N` reference names: N of ten digits or more is an external
// message id, a shorter N is a row id (`controler_notes`).
func notesMessageOnConn(ctx context.Context, c *sql.Conn, notesID string) (map[string]any, error) {
	if len(notesID) >= core.ApprovalNotesExternalIDDigits {
		return oneRow(ctx, c, guardNotesByRefSQL, notesID)
	}
	id, err := strconv.ParseInt(notesID, 10, 64)
	if err != nil {
		// a reference of fewer than ten ASCII digits always parses; anything else names no message
		return nil, nil //nolint:nilerr // an unreadable id names no message: the check refuses it
	}
	return oneRow(ctx, c, guardNotesByIDSQL, id)
}

// notesMessageForCheckOnConn builds the pure reading of one stored message for the notes check: the channel type,
// whether the owner said it, its text, its reception instant, and whether the application sent it. nil when the
// message row is not there: the check then refuses it as not found.
func notesMessageForCheckOnConn(ctx context.Context, c *sql.Conn,
	message map[string]any) (*core.NotesMessage, error) {
	if message == nil {
		return nil, nil
	}
	channelType := ""
	if channelID, ok := mapInt(message, "canal_id"); ok {
		channel, err := oneRow(ctx, c, guardNotesChannelSQL, channelID)
		if err != nil {
			return nil, err
		}
		if channel != nil {
			channelType = rowString(channel, "type")
		}
	}
	sent := false
	if ref := rowString(message, "ref_message"); ref != "" {
		hit, err := oneRow(ctx, c, guardOfTheAgentSQL, ref)
		if err != nil {
			return nil, err
		}
		sent = hit != nil
	}
	fromOwner, _ := mapInt(message, "de_titulaire")
	return &core.NotesMessage{ChannelType: channelType, FromOwner: fromOwner != 0,
		Text: rowString(message, "corps_texte"), ReceivedAt: rowString(message, "recu_le"),
		SentByApplication: sent}, nil
}

// recordNotesApprovalOnConn answers the stored approval of a verified notes message: the one already verified for
// that message when there is one, else a new row dated now.
func recordNotesApprovalOnConn(ctx context.Context, c *sql.Conn, message map[string]any, quote,
	now string) (int64, error) {
	messageID := mustInt(message, "id")
	existing, err := oneRow(ctx, c, "SELECT * FROM parole WHERE canal_fil=0 AND canal_msg=?", messageID)
	if err != nil {
		return 0, err
	}
	if existing != nil && rowString(existing, "statut_verif") == core.ApprovalStatusVerified &&
		rowString(existing, "source") == core.ApprovalSourceNotes {
		return mustInt(existing, "id"), nil
	}
	if _, err := c.ExecContext(ctx,
		"INSERT INTO parole (auteur, dite_le, citation, statut_verif, verifiee_le, source, ref_externe, "+
			"canal_fil, canal_msg) VALUES (?,?,?,?,?,?,?,?,?)",
		core.ApprovalAuthorNotes, message["recu_le"], quote, core.ApprovalStatusVerified, now,
		core.ApprovalSourceNotes, message["ref_message"], 0, messageID); err != nil {
		return 0, fmt.Errorf("record the notes approval: %w", err)
	}
	var id int64
	if err := c.QueryRowContext(ctx, "SELECT last_insert_rowid()").Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// notesCheckOnConn reads the cited notes message and checks it: the refusal of the core without a reach; under a
// reach, the narrow check that answers one refusal for every cause (#794). Either way the message must be recent and
// back no other write (core.ApprovalUseRefusals).
func (d *DB) notesCheckOnConn(ctx context.Context, c *sql.Conn, notesID, now string,
	tr *core.Translator) (map[string]any, core.ApprovalCheck, error) {
	if core.ApprovalControlFor(d.reach != nil, core.ApprovalCheckNotes) == core.ControlScopedNotes {
		message, check, err := d.scopedApprovalOnConn(ctx, c, notesID, now, tr)
		if err != nil {
			return nil, core.ApprovalCheck{}, err
		}
		return message, check, d.requireNotesDesignationsOnConn(ctx, c, message)
	}
	message, err := notesMessageOnConn(ctx, c, notesID)
	if err != nil {
		return nil, core.ApprovalCheck{}, err
	}
	msg, err := notesMessageForCheckOnConn(ctx, c, message)
	if err != nil {
		return nil, core.ApprovalCheck{}, err
	}
	check := core.VerifyNotesApproval(msg, tr)
	if check.Status != core.ApprovalStatusVerified {
		return nil, core.ApprovalCheck{}, core.NotesApprovalRefusal(check, notesID, tr)
	}
	if err := d.requireNotesDesignationsOnConn(ctx, c, message); err != nil {
		return nil, core.ApprovalCheck{}, err
	}
	used, err := d.messageApprovalSpentOnConn(ctx, c, mustInt(message, "id"))
	if err != nil {
		return nil, core.ApprovalCheck{}, err
	}
	row := core.ApprovalRow{Source: core.ApprovalSourceNotes, SaidAt: textPtr(message, "recu_le")}
	if refusals := core.ApprovalUseRefusals(row, used, now, tr); len(refusals) > 0 {
		return nil, core.ApprovalCheck{}, core.NewRefusals(refusals...)
	}
	return message, check, nil
}

// CheckNotesApproval verifies an approval of the owner's notes chat locally (`controler_notes`): the message
// exists, in a notes chat, from the owner, unmarked, not sent by the application, recent and unused. A refused check
// answers the refusal of the core; a verified one answers the id of the stored approval, the one already verified for
// that message when there is one, else a new row dated now, claimed for this call in the same transaction.
func (d *DB) CheckNotesApproval(ctx context.Context, notesID, now string, tr *core.Translator) (int64, error) {
	var id int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		message, check, err := d.notesCheckOnConn(ctx, c, notesID, now, tr)
		if err != nil {
			return err
		}
		recorded, err := recordNotesApprovalOnConn(ctx, c, message, check.Quote, now)
		if err != nil {
			return err
		}
		id = recorded
		return d.claimApprovalOnConn(ctx, c, recorded, now)
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// CheckNotesApprovalDryRun verifies a notes approval strictly read-only (`stocker=False`): checks the message and
// returns either an existing verified `parole` row or an unsaved verified record, without writing to SQLite.
func (d *DB) CheckNotesApprovalDryRun(ctx context.Context, notesID string, tr *core.Translator) (ApprovalRecord, error) {
	var record ApprovalRecord
	err := d.readConn(ctx, func(c *sql.Conn) error {
		message, check, err := d.notesCheckOnConn(ctx, c, notesID, d.nowISO(), tr)
		if err != nil {
			return err
		}
		messageID := mustInt(message, "id")
		existing, err := oneRow(ctx, c, "SELECT * FROM parole WHERE canal_fil=0 AND canal_msg=?", messageID)
		if err != nil {
			return err
		}
		if existing != nil && rowString(existing, "statut_verif") == core.ApprovalStatusVerified &&
			rowString(existing, "source") == core.ApprovalSourceNotes {
			record = approvalFromRow(existing)
			return nil
		}
		record = ApprovalRecord{
			Thread: 0, Message: messageID, SaidAt: textPtr(message, "recu_le"),
			Citation: &check.Quote, CheckStatus: core.ApprovalStatusVerified,
			Source: core.ApprovalSourceNotes, ExternalRef: textPtr(message, "ref_message"),
		}
		return nil
	})
	return record, err
}

// IsApprovalRefusal reports a refusal of the approval gate, as opposed to a storage failure.
func IsApprovalRefusal(err error) bool {
	var refusals *core.RefusalsError
	return errors.As(err, &refusals)
}
