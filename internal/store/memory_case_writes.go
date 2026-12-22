// The case writes (ported from `dossier_ouvrir`, `dossier_etat`, `dossier_lier` and
// `dossier_delier` of `assistant/services_memoire.py`): opening a case with its journal and burst,
// changing its status with the closure cascade, linking and unlinking an external object. The
// pure rules live in internal/core (memory_cases.go, memory_links.go); this file holds the SQL.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// The refusals of the case writes: named errors, the caller words them.
var (
	// ErrLinkNotFound: `case unlink` naming a link that is not there.
	ErrLinkNotFound = errors.New("link not found")
	// ErrLinkNotCase: `case unlink` naming a link that belongs to another object.
	ErrLinkNotCase = errors.New("link does not belong to a case")
)

// CaseFind reads one case lightly: its id and its state (`trouver(con, "dossier", ...)`).
func (d *DB) CaseFind(ctx context.Context, caseID int64) (CaseInfo, error) {
	var out CaseInfo
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id, etat FROM dossier WHERE id=?", caseID)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrCaseNotFound, caseID)
		}
		out = CaseInfo{ID: mustInt(row, "id"), State: rowString(row, "etat")}
		return nil
	})
	return out, err
}

// CaseInfo is one case as the writes read it before they act.
type CaseInfo struct {
	ID    int64
	State string
}

// CaseOpenInput is one `case open`: the title, the resolved topic and people (0 / none when
// absent), the state, the deadline (UTC ISO, "" for none), the never-retry flag and the message
// the case opens from (0 for none, the integer already read by the caller).
type CaseOpenInput struct {
	Title      string
	TopicID    int64
	PeopleIDs  []int64
	State      string
	Deadline   string
	NeverRetry bool
	FromID     int64
	By         string
	Now        string
}

// CaseOpenResult is what `case open` answers: the new case, its deadline ("" for none) and the
// messages the burst attached (empty without --from-message).
type CaseOpenResult struct {
	ID       int64
	Title    string
	State    string
	Deadline string
	Attached []int64
	From     bool
}

// CaseOpen opens a case (`dossier_ouvrir`): the case with its journal, the opening state line,
// its people, and — from a message — the open burst of its conversation, which joins the case.
func (d *DB) CaseOpen(ctx context.Context, in CaseOpenInput) (CaseOpenResult, error) {
	var out CaseOpenResult
	if err := d.requireCaseSource(in.FromID); err != nil {
		return out, err
	}
	err := d.tx(ctx, func(c *sql.Conn) error {
		var attached []int64
		if in.FromID != 0 {
			var err error
			attached, err = caseBurstOnConn(ctx, c, in.FromID)
			if err != nil {
				return err
			}
		}
		id, err := d.insertTracedOnConn(ctx, c, "dossier", in.By, 0, true,
			Field{Name: "titre", Value: in.Title},
			Field{Name: "sujet_id", Value: nullInt64(in.TopicID)},
			Field{Name: "etat", Value: in.State},
			Field{Name: "echeance", Value: nullString(in.Deadline)},
			Field{Name: "ne_jamais_relancer", Value: boolInt(in.NeverRetry)},
			Field{Name: "ouvert_le", Value: in.Now})
		if err != nil {
			return err
		}
		if err := d.admitCaseOnConn(ctx, c, id); err != nil {
			return err
		}
		if err := d.AddStateOnConn(ctx, c, "dossier_etat", id, in.State, in.By, "ouverture", 0, in.Now); err != nil {
			return err
		}
		for _, personID := range in.PeopleIDs {
			if _, err := d.insertTracedOnConn(ctx, c, "dossier_personne", in.By, 0, false,
				Field{Name: "dossier_id", Value: id}, Field{Name: "personne_id", Value: personID}); err != nil {
				return err
			}
		}
		for _, messageID := range attached { // visum#28: the open burst of the conversation joins the case
			if _, err := d.updateTracedOnConn(ctx, c, "message", messageID, in.By, 0,
				Field{Name: "dossier_id", Value: id}); err != nil {
				return err
			}
		}
		out = CaseOpenResult{ID: id, Title: in.Title, State: in.State, Deadline: in.Deadline,
			Attached: attached, From: in.FromID != 0}
		return nil
	})
	return out, err
}

// caseBurstOnConn answers the ids the burst of one message attaches (`_rafale_de` + `dossiers.rafale`).
func caseBurstOnConn(ctx context.Context, c *sql.Conn, fromID int64) ([]int64, error) {
	message, err := oneRow(ctx, c, readableMessageByIDSQL(), fromID)
	if err != nil {
		return nil, err
	}
	if message == nil {
		return nil, fmt.Errorf("%w: #%d", ErrMessageNotFound, fromID)
	}
	conversation, err := rowMap(ctx, c, "SELECT id, recu_le, statut, emetteur, de_titulaire, dossier_id "+
		"FROM message WHERE canal_id=?", mustInt(message, "canal_id"))
	if err != nil {
		return nil, err
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(core.ActiveCaseStates)), ",")
	activeRows, err := rowMap(ctx, c, "SELECT id FROM dossier WHERE etat IN ("+placeholders+")",
		stateArgs(core.ActiveCaseStates)...)
	if err != nil {
		return nil, err
	}
	active := make(map[int64]bool, len(activeRows))
	for _, row := range activeRows {
		active[mustInt(row, "id")] = true
	}
	return core.BurstCaseMessageIDs(caseMessagesOf(conversation), fromID, active), nil
}

// caseMessagesOf maps message rows to the pure reading of a conversation.
func caseMessagesOf(rows []map[string]any) []core.CaseMessage {
	out := make([]core.CaseMessage, 0, len(rows))
	for _, row := range rows {
		sender, known := mapText(row, "emetteur")
		caseID, caseKnown := int64(0), row["dossier_id"] != nil
		if caseKnown {
			caseID = mustInt(row, "dossier_id")
		}
		out = append(out, core.CaseMessage{
			ID: mustInt(row, "id"), Received: rowString(row, "recu_le"), Status: rowString(row, "statut"),
			Sender: sender, Known: known, FromOwner: mustInt(row, "de_titulaire") != 0,
			CaseID: caseID, CaseKnown: caseKnown,
		})
	}
	return out
}

// stateArgs binds the states of an IN clause.
func stateArgs(states []string) []any {
	args := make([]any, len(states))
	for i, state := range states {
		args[i] = state
	}
	return args
}

// CaseStateInput is one `case state`: the case, the new state, the reason (*string, nil for none),
// the deadline (UTC ISO, "" for none), the dry run, the approval id (0 for none) and the clock.
type CaseStateInput struct {
	CaseID   int64
	State    string
	Reason   *string
	Deadline string
	DryRun   bool
	ParoleID int64
	By       string
	Now      string
}

// CaseStateResult is what `case state` answers: the case, its state before and after, the deadline
// in force ("" for none) and — when the case closes — the messages the cascade closes and their
// coded reason.
type CaseStateResult struct {
	ID       int64
	Before   string
	State    string
	Deadline string
	Closing  bool
	Closed   []int64
	Reason   string
}

// CaseState changes a case's state (`dossier_etat`): the status log and the close stamp when the
// state stands, the deadline when it stands, and — closing or abandoning — the cascade that closes
// the case's open messages with the coded reason. The dry run answers the same plan, writing
// nothing.
func (d *DB) CaseState(ctx context.Context, in CaseStateInput) (CaseStateResult, error) {
	var out CaseStateResult
	plan := func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM dossier WHERE id=?", in.CaseID)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrCaseNotFound, in.CaseID)
		}
		out = CaseStateResult{ID: in.CaseID, Before: rowString(row, "etat"), State: in.State, Deadline: in.Deadline}
		if containsString(core.ClosedCaseStates, in.State) {
			if err := d.requireWholeCaseOnConn(ctx, c, in.CaseID); err != nil {
				return err
			}
			out.Closing = true
			messages, err := rowMap(ctx, c, "SELECT id, recu_le, statut, emetteur, de_titulaire, dossier_id "+
				"FROM message WHERE dossier_id=?", in.CaseID)
			if err != nil {
				return err
			}
			out.Closed = core.ClosedCaseMessageIDs(caseMessagesOf(messages))
			out.Reason = core.CaseClosedReason(in.CaseID)
		}
		return nil
	}
	if in.DryRun {
		return out, d.readConn(ctx, plan)
	}
	err := d.tx(ctx, func(c *sql.Conn) error {
		if err := plan(c); err != nil {
			return err
		}
		return d.caseStateWriteOnConn(ctx, c, in, &out)
	})
	return out, err
}

// caseStateWriteOnConn journals the state change and applies what the plan read: the close stamp
// when the state closes, the deadline when it stands, and the cascade that closes the case's open
// messages.
func (d *DB) caseStateWriteOnConn(ctx context.Context, c *sql.Conn, in CaseStateInput, out *CaseStateResult) error {
	if out.Before != in.State {
		reason := ""
		if in.Reason != nil {
			reason = *in.Reason
		}
		if err := d.AddStateOnConn(ctx, c, "dossier_etat", in.CaseID, in.State, in.By,
			reason, in.ParoleID, in.Now); err != nil {
			return err
		}
		closLe := any(nil)
		if containsString(core.ClosedCaseStates, in.State) {
			closLe = in.Now
		}
		if _, err := d.updateTracedOnConn(ctx, c, "dossier", in.CaseID, in.By, in.ParoleID,
			Field{Name: "clos_le", Value: closLe}); err != nil {
			return err
		}
	}
	if in.Deadline != "" {
		if _, err := d.updateTracedOnConn(ctx, c, "dossier", in.CaseID, in.By, in.ParoleID,
			Field{Name: "echeance", Value: in.Deadline}); err != nil {
			return err
		}
	}
	for _, messageID := range out.Closed { // visum#28: the case's open messages close with it
		if err := d.AddStateOnConn(ctx, c, "message_statut", messageID, "clos", in.By, out.Reason,
			in.ParoleID, in.Now); err != nil {
			return err
		}
	}
	return nil
}

// LinkInfo is one `lien` row as the unlink reads it.
type LinkInfo struct {
	ID          int64
	ObjectTable string
	ObjectID    int64
	System      string
	LinkType    string
	Value       string
}

// CaseLink attaches a link to a case (`dossier_lier` via `depot.lier`): idempotent on the exact
// (object, system, type, value); the answer is the link id.
func (d *DB) CaseLink(ctx context.Context, caseID int64, system, linkType, value string, label *string) (int64, error) {
	var out int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id FROM lien WHERE objet_table='dossier' AND objet_id=? "+
			"AND systeme=? AND type=? AND valeur=?", caseID, system, linkType, value)
		if err != nil {
			return err
		}
		if row != nil {
			out = mustInt(row, "id")
			return nil
		}
		var labelValue any
		if label != nil {
			labelValue = *label
		}
		id, err := d.insertTracedOnConn(ctx, c, "lien", "assistant", 0, false,
			Field{Name: "objet_table", Value: "dossier"},
			Field{Name: "objet_id", Value: caseID},
			Field{Name: "systeme", Value: system},
			Field{Name: "type", Value: linkType},
			Field{Name: "valeur", Value: value},
			Field{Name: "libelle", Value: labelValue})
		if err != nil {
			return err
		}
		out = id
		return nil
	})
	return out, err
}

// CaseUnlinkCheck reads one link and says whether `case unlink` may act on it (`dossier_delier`):
// ErrLinkNotFound when it is not there, ErrLinkNotCase when it belongs to another object.
func (d *DB) CaseUnlinkCheck(ctx context.Context, linkID int64) (LinkInfo, error) {
	var out LinkInfo
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM lien WHERE id=?", linkID)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrLinkNotFound, linkID)
		}
		out = LinkInfo{ID: mustInt(row, "id"), ObjectTable: rowString(row, "objet_table"),
			ObjectID: mustInt(row, "objet_id"), System: rowString(row, "systeme"),
			LinkType: rowString(row, "type"), Value: rowString(row, "valeur")}
		if out.ObjectTable != "dossier" {
			return fmt.Errorf("%w: %s", ErrLinkNotCase, out.ObjectTable)
		}
		if err := d.requireInReachOnConn(ctx, c, "dossier", out.ObjectID); err != nil {
			if errors.Is(err, ErrRowNotFound) { // the link of a case out of reach reads as no link
				return fmt.Errorf("%w: #%d", ErrLinkNotFound, linkID)
			}
			return err
		}
		return nil
	})
	return out, err
}

// CaseUnlink removes one link (`depot.delier`): the row goes, the history keeps its shape.
func (d *DB) CaseUnlink(ctx context.Context, link LinkInfo, paroleID int64, by string) error {
	before := fmt.Sprintf("%s:%s:%s", link.System, link.LinkType, link.Value)
	return d.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "DELETE FROM lien WHERE id=?", link.ID); err != nil {
			return fmt.Errorf("delete the link #%d: %w", link.ID, err)
		}
		return d.historizeOnConn(ctx, c, "lien", link.ID, "lien", before, nil, by, paroleID)
	})
}

// boolInt is a flag as the schema stores it: 1 or 0.
func boolInt(flag bool) int64 {
	if flag {
		return 1
	}
	return 0
}
