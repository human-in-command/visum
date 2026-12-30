//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// "" for a base born without converted rules. Read from the rules, closed ones included, so the date is kept in
// one place: an invitation answer collected before it stays as hidden as it was.
func followDefaultsSince(ctx context.Context, c *sql.Conn) (string, error) {
	row, err := oneRow(ctx, c, "SELECT MIN(valide_du) AS d FROM follow_rule WHERE origine IS NOT NULL")
	if err != nil || row == nil {
		return "", err
	}
	return rowString(row, "d"), nil
}

type FollowRuleState struct {
	Found   bool
	ValidTo *string
	Origin  string
}

func (d *DB) FollowRuleStates(ctx context.Context, ids []int64) (map[int64]FollowRuleState, error) {
	out := map[int64]FollowRuleState{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for _, id := range ids {
			row, err := oneRow(ctx, c, "SELECT valide_au, origine FROM follow_rule WHERE id=?", id)
			if err != nil {
				return err
			}
			if row != nil {
				out[id] = FollowRuleState{Found: true, ValidTo: textPtr(row, "valide_au"), Origin: rowString(row, "origine")}
			}
		}
		return nil
	})
	return out, err
}

// All or none.
func (d *DB) FollowRemoveAll(ctx context.Context, ids []int64, paroleID int64, by, now string) ([]FollowLine, error) {
	return d.changeFollowRules(ctx, ids, []followFieldChange{{column: "valide_au", after: now}}, paroleID, by)
}

// A confirmed rule keeps its level and its last rank.
func (d *DB) FollowConfirm(ctx context.Context, ids []int64, paroleID int64, by string) ([]FollowLine, error) {
	return d.changeFollowRules(ctx, ids, []followFieldChange{
		{column: "origine", before: core.FollowOriginDefault, after: core.FollowOriginConfirmed},
		{column: "parole_id", after: nullInt64(paroleID)},
	}, paroleID, by)
}

type followFieldChange struct {
	column        string
	before, after any
}

func (d *DB) changeFollowRules(ctx context.Context, ids []int64, changes []followFieldChange,
	paroleID int64, by string) ([]FollowLine, error) {
	out := make([]FollowLine, 0, len(ids))
	err := d.txKeeping(ctx, paroleID, func(c *sql.Conn) error {
		for _, id := range ids {
			sets := make([]string, len(changes))
			args := make([]any, 0, len(changes)+1)
			for i, change := range changes {
				sets[i] = change.column + "=?"
				args = append(args, change.after)
			}
			args = append(args, id)
			statement := "UPDATE follow_rule SET " + strings.Join(sets, ", ") + " WHERE id=?"
			if _, err := c.ExecContext(ctx, statement, args...); err != nil {
				return fmt.Errorf("update follow_rule #%d: %w", id, err)
			}
			for _, change := range changes {
				if err := d.historizeOnConn(ctx, c, "follow_rule", id, change.column,
					change.before, change.after, by, paroleID); err != nil {
					return err
				}
			}
			line, err := followLineByID(ctx, c, id)
			if err != nil {
				return err
			}
			out = append(out, line)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func isBareMeetingAnswer(m core.SourceMessage, channelType string) bool {
	_, ok := core.MeetingAnswerWithoutText(core.TriageMessage{
		MeetingResponse: core.StoredMeetingResponse(m.MeetingResponse), Body: m.Body, Subject: m.Subject,
		ChannelType: channelType,
	})
	return ok
}
