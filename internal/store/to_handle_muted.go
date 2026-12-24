// What a rule kept mute since the previous checkpoint (visum#960): one count for each rule, so that a silence is
// seen and not only counted as "hidden".

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

// MutedByRule is one rule and the messages it muted. Line is nil under a reach: a rule may name what it hides.
type MutedByRule struct {
	RuleID   int64
	Messages int
	Line     *FollowLine
}

// mutedCounts counts the messages a rule mutes among those collected after bound. Pure.
func mutedCounts(pairs []TriagePair, bound string) []MutedByRule {
	after, err := core.ParseUTC(bound)
	if err != nil {
		return nil
	}
	counts := map[int64]int{}
	for _, pair := range pairs {
		state := pair.State
		if state.State != core.StateInformational || state.Cause != "mute" || state.Rule == nil ||
			state.Rule.ID == nil || pair.Message.CreatedAt == nil {
			continue
		}
		created, err := core.ParseUTC(*pair.Message.CreatedAt)
		if err == nil && created.After(after) {
			counts[*state.Rule.ID]++
		}
	}
	out := make([]MutedByRule, 0, len(counts))
	for id, n := range counts {
		out = append(out, MutedByRule{RuleID: id, Messages: n})
	}
	slices.SortFunc(out, func(a, b MutedByRule) int { return cmp.Compare(a.RuleID, b.RuleID) })
	return out
}

// mutedSince is mutedCounts with the text of each rule, left out under a reach.
func (d *DB) mutedSince(ctx context.Context, c *sql.Conn, pairs []TriagePair, bound string) ([]MutedByRule, error) {
	out := mutedCounts(pairs, bound)
	if d.reach != nil {
		return out, nil
	}
	for i := range out {
		line, err := followLineByID(ctx, c, out[i].RuleID)
		if err != nil {
			return nil, err
		}
		out[i].Line = &line
	}
	return out, nil
}
