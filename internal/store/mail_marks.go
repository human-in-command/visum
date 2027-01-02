// A mark row is deleted only when nothing was sent, for a reason that says nothing about the mail;
// a write that may have left stays, so that nobody replays it (visum#843).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// Kind and Record are "" when the mail has no mark row.
type MarkMail struct {
	ID          int64
	Ref         string
	ChannelType string
	Connector   string
	AccountID   *int64
	OwnerMarked bool
	Record      core.MarkState
	Kind        core.MarkKind
}

const markMailSQL = `SELECT m.id, m.ref_message, c.type AS canal_type, c.systeme, c.compte_id,
    COALESCE(mm.flagged,0) AS flagged, k.state, k.kind
    FROM message m
    LEFT JOIN canal c ON c.id=m.canal_id
    LEFT JOIN message_mail mm ON mm.message_id=m.id
    LEFT JOIN mail_mark k ON k.message_id=m.id
    WHERE `

func markMailOf(row map[string]any) MarkMail {
	return MarkMail{
		ID: mustInt(row, "id"), Ref: rowString(row, "ref_message"), ChannelType: rowString(row, "canal_type"),
		Connector: rowString(row, "systeme"), AccountID: intPtr(row, "compte_id"),
		OwnerMarked: mustInt(row, "flagged") != 0, Record: core.MarkState(rowString(row, "state")),
		Kind: core.MarkKind(rowString(row, "kind")),
	}
}

func (d *DB) MarkMails(ctx context.Context, ids []int64) (map[int64]MarkMail, error) {
	out := map[int64]MarkMail{}
	if len(ids) == 0 {
		return out, nil
	}
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = strconv.FormatInt(id, 10)
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, markMailSQL+"m.id IN ("+strings.Join(list, ",")+")")
		if err != nil {
			return err
		}
		for _, row := range rows {
			mail := markMailOf(row)
			out[mail.ID] = mail
		}
		return nil
	})
	return out, err
}

// found is false for a sealed mail, as for a missing one.
func (d *DB) MarkMail(ctx context.Context, id int64) (mail MarkMail, found bool, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, markMailSQL+"m.id=? AND "+unsealedMessageCondition("m"), id)
		if err != nil || row == nil {
			return err
		}
		mail, found = markMailOf(row), true
		return nil
	})
	return mail, found, err
}

// The hourly cap weighs these attempts.
func (d *DB) MarkAttemptsSince(ctx context.Context, since string) (n int, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx, "SELECT COUNT(*) FROM mail_mark WHERE origin=? AND attempted_at>?",
			core.MarkByCode, since).Scan(&n)
	})
	if err != nil {
		return 0, fmt.Errorf("count the marks of the last hour: %w", err)
	}
	return n, nil
}

// Counts through `message`, so a key with a reach counts its own marks only.
const markProblemsSQL = "SELECT COALESCE(SUM(k.state='failed'),0), " +
	"COALESCE(SUM(k.state IN ('reserved','uncertain')),0) FROM mail_mark k JOIN message m ON m.id=k.message_id"

func (d *DB) MarkProblems(ctx context.Context) (failed, uncertain int, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx, markProblemsSQL).Scan(&failed, &uncertain)
	})
	if err != nil {
		return 0, 0, fmt.Errorf("count the failed marks: %w", err)
	}
	return failed, uncertain, nil
}

var ErrMarkTaken = errors.New("the mail already has a mark record")

// The reservation is refused when the state changed since From was read.
type MarkReservation struct {
	MessageID  int64
	Kind       core.MarkKind
	Origin     string
	From       core.MarkState
	ApprovalID int64
	Now        string
}

func (d *DB) ReserveMark(ctx context.Context, in MarkReservation) (id int64, err error) {
	var approval any
	if in.ApprovalID != 0 {
		approval = in.ApprovalID
	}
	err = d.tx(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id, state FROM mail_mark WHERE message_id=?", in.MessageID)
		if err != nil {
			return err
		}
		if row == nil {
			if in.From != core.MarkNone {
				return ErrMarkTaken
			}
			res, err := c.ExecContext(ctx, "INSERT INTO mail_mark (message_id, kind, state, origin, attempted_at, "+
				"parole_id) VALUES (?,?,?,?,?,?)", in.MessageID, string(in.Kind), string(core.MarkReserved), in.Origin,
				in.Now, approval)
			if err != nil {
				return fmt.Errorf("reserve the mark of the message #%d: %w", in.MessageID, err)
			}
			id, err = res.LastInsertId()
			return err
		}
		if core.MarkState(rowString(row, "state")) != in.From {
			return ErrMarkTaken
		}
		id = mustInt(row, "id")
		if _, err := c.ExecContext(ctx, "UPDATE mail_mark SET kind=?, state=?, origin=?, attempted_at=?, parole_id=?, "+
			"detail=NULL WHERE id=?", string(in.Kind), string(core.MarkReserved), in.Origin, in.Now, approval,
			id); err != nil {
			return fmt.Errorf("reserve the mark of the message #%d: %w", in.MessageID, err)
		}
		return nil
	})
	return id, err
}

// Runs even when the call was cancelled: the outcome of a write that left must be kept.
func (d *DB) SettleMark(ctx context.Context, id int64, state core.MarkState, detail string) error {
	var why any
	if detail != "" {
		why = detail
	}
	return d.tx(context.WithoutCancel(ctx), func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE mail_mark SET state=?, detail=? WHERE id=?", string(state), why,
			id); err != nil {
			return fmt.Errorf("record the mark %s%d: %w", core.MarkRefPrefix, id, err)
		}
		return nil
	})
}

// Only for a reservation for which nothing left.
func (d *DB) ReleaseMark(ctx context.Context, id int64, from core.MarkState) error {
	if from != core.MarkNone {
		return d.SettleMark(ctx, id, from, "")
	}
	return d.tx(context.WithoutCancel(ctx), func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "DELETE FROM mail_mark WHERE id=?", id); err != nil {
			return fmt.Errorf("release the mark %s%d: %w", core.MarkRefPrefix, id, err)
		}
		return nil
	})
}

func (d *DB) MarkingStatus(ctx context.Context) (core.MarkingStatus, error) {
	status := core.MarkingStatus{}
	enabled, since, err := d.MarkingSetting(ctx)
	if err != nil {
		return status, err
	}
	status.Enabled = enabled
	if status.Failed, status.Uncertain, err = d.MarkProblems(ctx); err != nil || !enabled {
		return status, err
	}
	candidates, err := d.MarkCandidates(ctx, since)
	if err != nil {
		return status, err
	}
	// Pending is what the code would mark with no gate at all.
	plan := core.PlanMarks(core.MarkGate{Enabled: true, Since: since, HourlyCap: len(candidates)}, candidates)
	status.Pending = len(plan.Mark)
	return status, nil
}

func (d *DB) MarkingSetting(ctx context.Context) (enabled bool, since string, err error) {
	value, _, err := d.Setting(ctx, core.SettingKey(core.SettingMarking, ""))
	if err != nil || value != "true" {
		return false, "", err
	}
	since, _, err = d.Setting(ctx, core.MarkingSinceKey)
	return true, since, err
}

// Reads `message` so that a key with a reach sees its own only.
func unmarkedMailSQL() string {
	return "WITH open_ids(id) AS MATERIALIZED (" + triageOpenUnionSQL("id") + ") " +
		"SELECT DISTINCT c.systeme FROM open_ids CROSS JOIN message m ON m.id=open_ids.id " +
		"CROSS JOIN canal c ON c.id=m.canal_id " +
		"LEFT JOIN message_mail mm ON mm.message_id=m.id LEFT JOIN mail_mark k ON k.message_id=m.id " +
		"WHERE c.type='" + core.ChannelMail + "' AND m.cree_le>=? " +
		"AND k.message_id IS NULL AND COALESCE(mm.flagged,0)=0"
}

func (d *DB) marksWaiting(ctx context.Context, since string) (waiting bool, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, unmarkedMailSQL(), since)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if _, marks := core.MarkKindOf(rowString(row, "systeme")); marks {
				waiting = true
			}
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("look for mails waiting for a mark: %w", err)
	}
	return waiting, nil
}

func (d *DB) MarkCandidates(ctx context.Context, since string) ([]core.MarkCandidate, error) {
	// The triage list reads every open message: not worth it when no recent mail could take a mark.
	waiting, err := d.marksWaiting(ctx, since)
	if err != nil || !waiting {
		return nil, err
	}
	pairs, err := d.TriageList(ctx, TriageOptions{})
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	recent := []TriagePair{}
	for _, pair := range pairs {
		m := pair.Message
		if m.ChannelType == nil || *m.ChannelType != core.ChannelMail || m.CreatedAt == nil || *m.CreatedAt < since {
			continue
		}
		ids = append(ids, m.ID)
		recent = append(recent, pair)
	}
	mails, err := d.MarkMails(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]core.MarkCandidate, 0, len(recent))
	for _, pair := range recent {
		mail := mails[pair.Message.ID]
		out = append(out, core.MarkCandidate{MessageID: mail.ID, Connector: mail.Connector,
			ChannelType: mail.ChannelType, State: pair.State.State, CollectedAt: *pair.Message.CreatedAt,
			OwnerMarked: mail.OwnerMarked, Record: mail.Record})
	}
	return out, nil
}
