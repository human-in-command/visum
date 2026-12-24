// The depot names the creating key (#796) on every insert, so that no writer can forget it.

package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

const creatorKeyColumn = "client_key_id"

var creatorKeyTables = []string{"preflight", "proposition", "envoi"}

// The zero value is a call without a client key. tr words the refusals.
func (d *DB) SetCallerKey(by core.KeyCaller, tr *core.Translator) { d.keyCaller, d.keyTr = by, tr }

func withCreatorKey(table string, callerKey int64, values []Field) []Field {
	if callerKey == 0 || !slices.Contains(creatorKeyTables, table) {
		return values
	}
	return append(slices.Clip(values), Field{Name: creatorKeyColumn, Value: callerKey})
}

// It reads `main`: a reach decides what a key sees, not whose row it is.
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

// Always true without a reach.
func (d *DB) rowShownOnConn(ctx context.Context, c *sql.Conn, row core.Designation) (bool, error) {
	if d.reach == nil {
		return true, nil
	}
	found, err := oneRow(ctx, c, "SELECT id FROM "+row.Table+" WHERE id=?", row.ID)
	return found != nil, err
}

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

// The text of the message answered is checked too.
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

// The stored approval keeps only the beginning of its text: a restricted key reads the message again,
// and the one it answers. A failure to read refuses the approval.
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

// For the dry runs, which record no approval.
func (d *DB) RequireDesignated(ctx context.Context, words string) error {
	if d.keyCaller.Unrestricted() {
		return nil
	}
	return d.readConn(ctx, func(c *sql.Conn) error { return d.requireDesignatedOnConn(ctx, c, core.ApprovalDeclare, words) })
}

// "" when no key created it.
func (d *DB) CreatorLabel(ctx context.Context, table string, id int64) (string, error) {
	var creator core.RowCreator
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		creator, _, err = creatorOnConn(ctx, c, core.Designation{Table: table, ID: id})
		return err
	})
	return creator.Label, err
}
