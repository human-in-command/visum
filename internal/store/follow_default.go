// The rules migration 70 converted (visum#960): when the base was converted, confirming them, and removing several
// rules under one approval.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// followDefaultsSince is when the base was converted, "" for a base born without converted rules. It is read from
// the rules themselves, closed ones included, so that the date is kept in one place: an answer to an invitation
// collected before it stays as hidden as it was, instead of all of them coming back at once.
func followDefaultsSince(ctx context.Context, c *sql.Conn) (string, error) {
	row, err := oneRow(ctx, c, "SELECT MIN(valide_du) AS d FROM follow_rule WHERE origine IS NOT NULL")
	if err != nil || row == nil {
		return "", err
	}
	return rowString(row, "d"), nil
}

// FollowRuleState is what a change of several rules checks of each.
type FollowRuleState struct {
	Found   bool
	ValidTo *string
	Origin  string
}

// FollowRuleStates reads the state of each listed rule.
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

// FollowRemoveAll closes the active rules and returns them, all or none.
func (d *DB) FollowRemoveAll(ctx context.Context, ids []int64, paroleID int64, by, now string) ([]FollowLine, error) {
	return d.changeFollowRules(ctx, ids, "valide_au", nil, now, paroleID, by)
}

// FollowConfirm marks converted rules as confirmed: they keep their level and their last rank.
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

// isBareMeetingAnswer says whether a collected message answers an invitation and says nothing else.
func isBareMeetingAnswer(m core.SourceMessage, channelType string) bool {
	_, ok := core.MeetingAnswerWithoutText(core.TriageMessage{
		MeetingResponse: core.StoredMeetingResponse(m.MeetingResponse), Body: m.Body, Subject: m.Subject,
		ChannelType: channelType,
	})
	return ok
}
