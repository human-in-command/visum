// The creating key of a pre-flight, a proposal or a send (#796): the depot names it on every row it inserts in one of
// those tables, so that no writer of one can forget it.

package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

const creatorKeyColumn = "client_key_id"

// creatorKeyTables are the tables whose rows record the client key that created them.
var creatorKeyTables = []string{"preflight", "proposition", "envoi"}

// SetCallerKey names the client key that authenticated the call, the zero value without one: the creator of the
// pre-flights, proposals and sends this depot inserts, and who their use is checked against. tr words the refusals.
func (d *DB) SetCallerKey(by core.KeyCaller, tr *core.Translator) { d.keyCaller, d.keyTr = by, tr }

// withCreatorKey is the values of an insert into table, with the creating key when the table records it and a key
// authenticated the call. Pure.
func withCreatorKey(table string, callerKey int64, values []Field) []Field {
	if callerKey == 0 || !slices.Contains(creatorKeyTables, table) {
		return values
	}
	return append(slices.Clip(values), Field{Name: creatorKeyColumn, Value: callerKey})
}

// creatorOnConn is the creating key of a pre-flight or a proposal, found false when the row is not there. It reads
// `main`: a reach decides what a key sees, not whose row it is.
func creatorOnConn(ctx context.Context, c *sql.Conn, row core.Designation) (core.RowCreator, bool, error) {
	if row.Table != core.OwnedPreflight && row.Table != core.OwnedProposal {
		return core.RowCreator{}, false, fmt.Errorf("no creating key to read on %q", row.Table)
	}
	found, err := oneRow(ctx, c, "SELECT t.client_key_id, k.label FROM main."+row.Table+
		" t LEFT JOIN main.client_key k ON k.id=t.client_key_id WHERE t.id=?", row.ID)
	if err != nil || found == nil {
		return core.RowCreator{}, false, err
	}
	id, _ := mapInt(found, creatorKeyColumn)
	return core.RowCreator{KeyID: id, Label: rowString(found, "label")}, true, nil
}

// rowShownOnConn says whether the reach of the call shows a pre-flight or a proposal, read through the cut. Always
// without a reach.
func (d *DB) rowShownOnConn(ctx context.Context, c *sql.Conn, row core.Designation) (bool, error) {
	if d.reach == nil {
		return true, nil
	}
	found, err := oneRow(ctx, c, "SELECT id FROM "+row.Table+" WHERE id=?", row.ID)
	return found != nil, err
}

// requireCreatorOnConn refuses the caller a row it may not use (core.UseRefusal).
func (d *DB) requireCreatorOnConn(ctx context.Context, c *sql.Conn, row core.Designation, cited bool,
	step core.ApprovalStep) error {
	if d.keyCaller.Unrestricted() {
		return nil
	}
	creator, found, err := creatorOnConn(ctx, c, row)
	if err != nil {
		return err
	}
	shown, err := d.rowShownOnConn(ctx, c, row)
	if err != nil {
		return err
	}
	return core.UseRefusal(row, creator, found, shown, cited, d.keyCaller, step, d.keyTr)
}

// RequireCreator refuses the caller the use of a pre-flight or a proposal another key created.
func (d *DB) RequireCreator(ctx context.Context, table string, id int64) error {
	if d.keyCaller.Unrestricted() {
		return nil
	}
	return d.readConn(ctx, func(c *sql.Conn) error {
		return d.requireCreatorOnConn(ctx, c, core.Designation{Table: table, ID: id}, false, core.ApprovalDeclare)
	})
}

// RequireDecidable refuses the caller the answer to a proposal it may not decide (core.MayDecideProposal). One that is
// not there or that the reach does not show is left to the gate of the targets and to the verb, which answer both as
// missing.
func (d *DB) RequireDecidable(ctx context.Context, id int64) error {
	row := core.Designation{Table: core.OwnedProposal, ID: id}
	return d.readConn(ctx, func(c *sql.Conn) error {
		creator, found, err := creatorOnConn(ctx, c, row)
		if err != nil || !found || core.MayDecideProposal(creator.KeyID, d.keyCaller, d.reach != nil) {
			return err
		}
		shown, err := d.rowShownOnConn(ctx, c, row)
		if err != nil || !shown {
			return err
		}
		return core.NewRefusals(core.DecisionRefusal(row, creator, d.reach != nil, d.keyTr))
	})
}

// requireDesignatedOnConn refuses an approval whose texts name a pre-flight or a proposal the caller may not use.
func (d *DB) requireDesignatedOnConn(ctx context.Context, c *sql.Conn, step core.ApprovalStep,
	texts ...string) error {
	if d.keyCaller.Unrestricted() {
		return nil
	}
	for _, row := range core.DesignatedRows(texts...) {
		if err := d.requireCreatorOnConn(ctx, c, row, true, step); err != nil {
			return err
		}
	}
	return nil
}

// requireNotesDesignationsOnConn is requireDesignatedOnConn for a message of the notes chat: its text, and the text of
// the message it answers.
func (d *DB) requireNotesDesignationsOnConn(ctx context.Context, c *sql.Conn, message map[string]any) error {
	if d.keyCaller.Unrestricted() {
		return nil
	}
	texts := []string{rowString(message, "corps_texte")}
	if repliedID, ok := mapInt(message, "repond_a_id"); ok {
		replied, err := oneRow(ctx, c, "SELECT corps_texte FROM main.message WHERE id=?", repliedID)
		if err != nil {
			return err
		}
		if replied != nil {
			texts = append(texts, rowString(replied, "corps_texte"))
		}
	}
	return d.requireDesignatedOnConn(ctx, c, core.ApprovalCheckNotes, texts...)
}

// RequireBridgeDesignations is requireDesignatedOnConn for a message of the control bridge. The stored approval keeps
// only the beginning of its text: a restricted key reads the message again, and the one it answers. read is that
// message when the call already has it. A failure to read refuses the approval.
func (d *DB) RequireBridgeDesignations(ctx context.Context, req BridgeApprovalRequest, read *core.BridgeMessage) error {
	if d.keyCaller.Unrestricted() {
		return nil
	}
	if read == nil {
		var err error
		if read, err = req.Read(ctx); err != nil {
			return err
		}
		if read == nil {
			return core.NewRefusals(core.Refusal{Code: core.CodeApprovalUnverified,
				Reason: d.keyTr.T("refus.parole.introuvable"), Rule: d.keyTr.T("regle.parole_titulaire")})
		}
	}
	texts := []string{read.Words()}
	if read.ReplyTo != 0 && req.ReadMessage != nil {
		replied, err := req.ReadMessage(ctx, read.ReplyTo)
		if err != nil {
			return err
		}
		if replied != nil {
			texts = append(texts, replied.Words())
		}
	}
	return d.readConn(ctx, func(c *sql.Conn) error {
		return d.requireDesignatedOnConn(ctx, c, core.ApprovalAskBridge, texts...)
	})
}

// RequireDesignated refuses an approval, given in these words, that names a pre-flight or a proposal the caller may
// not use: for the dry runs, which record no approval.
func (d *DB) RequireDesignated(ctx context.Context, words string) error {
	if d.keyCaller.Unrestricted() {
		return nil
	}
	return d.readConn(ctx, func(c *sql.Conn) error { return d.requireDesignatedOnConn(ctx, c, core.ApprovalDeclare, words) })
}

// CreatorLabel is the label of the key that created a pre-flight or a proposal, "" when none did.
func (d *DB) CreatorLabel(ctx context.Context, table string, id int64) (string, error) {
	var creator core.RowCreator
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		creator, _, err = creatorOnConn(ctx, c, core.Designation{Table: table, ID: id})
		return err
	})
	return creator.Label, err
}
