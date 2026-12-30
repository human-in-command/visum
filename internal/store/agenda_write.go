// Each agenda write runs in one transaction: a refusal leaves nothing behind.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var ErrBlockNotLinked = errors.New("the block is not linked to any invitation")

type AgendaConcernedConflict struct {
	With    *string
	Minutes int
}

type AgendaDecisionWriteInput struct {
	Event      core.AgendaEvent
	Key        string
	Decision   string
	Reason     *string
	Source     string
	ApprovalID int64
	By         string
	NowISO     string
	Location   *time.Location
}

// When a decision blocked the write, only Blocker is set.
type AgendaDecisionWriteResult struct {
	Blocker   *core.AgendaDecision
	Decision  *AgendaDecisionLine
	Created   bool
	Conflicts []AgendaConcernedConflict
}

// A note of the assistant never replaces what the owner said.
func (d *DB) AgendaDecisionWrite(ctx context.Context, in AgendaDecisionWriteInput) (AgendaDecisionWriteResult, error) {
	var out AgendaDecisionWriteResult
	var id int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		decisions, err := agendaDecisionsOnConn(ctx, c)
		if err != nil {
			return err
		}
		if out.Blocker = core.DecisionBlocker(in.Event, decisions, in.Key, in.Decision, in.Source); out.Blocker != nil {
			return nil
		}
		var approval any
		if in.ApprovalID != 0 {
			approval = in.ApprovalID
		}
		var reason, uid any
		if in.Reason != nil {
			reason = *in.Reason
		}
		if in.Event.ICalUID != nil {
			uid = *in.Event.ICalUID
		}
		id, out.Created, err = d.versionOnConn(ctx, c, "reunion_decision",
			[]Field{{Name: "cle", Value: in.Key}},
			[]Field{{Name: "evenement_id", Value: in.Event.ID}, {Name: "ical_uid", Value: uid},
				{Name: "decision", Value: in.Decision}, {Name: "raison", Value: reason},
				{Name: "source", Value: in.Source}, {Name: "parole_id", Value: approval}},
			"", in.By, in.ApprovalID)
		return err
	})
	if err != nil || out.Blocker != nil {
		return out, err
	}
	d.KeepApproval(in.ApprovalID)
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM reunion_decision WHERE id=?", id)
		if err != nil {
			return err
		}
		if row != nil {
			decision := agendaDecisionOfRow(row)
			out.Decision = decisionLineOf(&decision, in.Location)
		}
		out.Conflicts, err = concernedConflicts(ctx, c, in)
		return err
	})
	return out, err
}

func concernedConflicts(ctx context.Context, c *sql.Conn, in AgendaDecisionWriteInput) ([]AgendaConcernedConflict, error) {
	events, err := agendaEventsQuery(ctx, c, in.Event.StartISO, in.Event.EndISO, in.NowISO, false, in.Location)
	if err != nil {
		return nil, err
	}
	linked, err := agendaLinkedPairsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	pairs, err := core.FindConflicts(events, linked, in.Location)
	if err != nil {
		return nil, err
	}
	out := []AgendaConcernedConflict{}
	for _, pair := range pairs {
		switch in.Event.ID {
		case pair.A.ID:
			out = append(out, AgendaConcernedConflict{With: pair.B.Subject, Minutes: pair.Minutes})
		case pair.B.ID:
			out = append(out, AgendaConcernedConflict{With: pair.A.Subject, Minutes: pair.Minutes})
		}
	}
	return out, nil
}

type AgendaLinkInput struct {
	Block      core.AgendaEvent
	Invitation core.AgendaEvent
	Confirmed  bool
	Reason     *string
	ApprovalID int64
	By         string
}

type AgendaLinkResult struct {
	Link    OrderedRow
	Created bool
}

func (d *DB) AgendaLinkWrite(ctx context.Context, in AgendaLinkInput) (AgendaLinkResult, error) {
	var out AgendaLinkResult
	err := d.txKeeping(ctx, in.ApprovalID, func(c *sql.Conn) error {
		existing, err := oneRow(ctx, c, "SELECT * FROM agenda_lien WHERE bloc_evenement_id=? AND invitation_evenement_id=?",
			in.Block.ID, in.Invitation.ID)
		if err != nil {
			return err
		}
		var id int64
		if existing != nil {
			id = mustInt(existing, "id")
			err = d.updateLinkOnConn(ctx, c, id, existing, in)
		} else {
			out.Created = true
			id, err = d.insertLinkOnConn(ctx, c, in)
		}
		if err != nil {
			return err
		}
		if !in.Block.Block {
			if _, err := d.updateOnConn(ctx, c, "evenement", in.Block.ID, in.By, in.ApprovalID,
				Field{Name: "bloc", Value: int64(1)}); err != nil {
				return err
			}
		}
		rows, err := orderedRows(ctx, c, "SELECT * FROM agenda_lien WHERE id=?", id)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return fmt.Errorf("%w: agenda_lien #%d", ErrRowNotFound, id)
		}
		out.Link = rows[0]
		return nil
	})
	return out, err
}

// The stored reason and approval are kept when none is given.
func (d *DB) updateLinkOnConn(ctx context.Context, c *sql.Conn, id int64, existing map[string]any,
	in AgendaLinkInput) error {
	state := existing["statut"]
	if in.Confirmed {
		state = core.LinkConfirmed
	}
	reason := existing["raison"]
	if in.Reason != nil && *in.Reason != "" {
		reason = *in.Reason
	}
	approval := existing["parole_id"]
	if in.ApprovalID != 0 {
		approval = in.ApprovalID
	}
	_, err := d.updateOnConn(ctx, c, "agenda_lien", id, in.By, in.ApprovalID,
		Field{Name: "statut", Value: state}, Field{Name: "raison", Value: reason},
		Field{Name: "retire_le", Value: nil}, Field{Name: "parole_id", Value: approval})
	return err
}

func (d *DB) insertLinkOnConn(ctx context.Context, c *sql.Conn, in AgendaLinkInput) (int64, error) {
	var reason, approval any
	if in.Reason != nil {
		reason = *in.Reason
	}
	if in.ApprovalID != 0 {
		approval = in.ApprovalID
	}
	return d.insertOnConn(ctx, c, "agenda_lien", in.By, in.ApprovalID, true,
		Field{Name: "bloc_evenement_id", Value: in.Block.ID},
		Field{Name: "invitation_evenement_id", Value: in.Invitation.ID},
		Field{Name: "statut", Value: core.LinkStateOf(in.Confirmed)}, Field{Name: "raison", Value: reason},
		Field{Name: "parole_id", Value: approval}, Field{Name: "par", Value: in.By})
}

// Only logs that the removal was proposed to the owner: nothing is removed.
func (d *DB) AgendaProposeRemoval(ctx context.Context, blockID int64, nowISO, by string) ([]int64, error) {
	ids := []int64{}
	err := d.tx(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT * FROM agenda_lien WHERE bloc_evenement_id=? AND retire_le IS NULL", blockID)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return ErrBlockNotLinked
		}
		for _, row := range rows {
			id := mustInt(row, "id")
			if _, err := d.updateOnConn(ctx, c, "agenda_lien", id, by, 0,
				Field{Name: "retrait_propose_le", Value: nowISO}); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return nil
	})
	return ids, err
}
