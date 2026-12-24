//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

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
	return d.changeFollowRules(ctx, ids, "valide_au", nil, now, paroleID, by)
}

// A confirmed rule keeps its level and its last rank.
func (d *DB) FollowConfirm(ctx context.Context, ids []int64, paroleID int64, by string) ([]FollowLine, error) {
	return d.changeFollowRules(ctx, ids, "origine", core.FollowOriginDefault, core.FollowOriginConfirmed, paroleID, by)
}

func (d *DB) changeFollowRules(ctx context.Context, ids []int64, column string, before any, after string,
	paroleID int64, by string) ([]FollowLine, error) {
	out := make([]FollowLine, 0, len(ids))
	err := d.tx(ctx, func(c *sql.Conn) error {
		for _, id := range ids {
			if _, err := c.ExecContext(ctx, "UPDATE follow_rule SET "+column+"=? WHERE id=?", after, id); err != nil {
				return fmt.Errorf("set %s of follow_rule #%d: %w", column, id, err)
			}
			if err := d.historizeOnConn(ctx, c, "follow_rule", id, column, before, after, by, paroleID); err != nil {
				return err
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
