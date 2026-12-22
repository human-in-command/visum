// The effective order of the listed follow rules (visum#808): the active ones as the resolver reads
// them, then the removed ones.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

// withFollowConditions fills the compiled form of each line from its condition rows.
func withFollowConditions(ctx context.Context, c *sql.Conn, rows []map[string]any) ([]FollowLine, error) {
	stored, err := rowMap(ctx, c,
		"SELECT rule_id, clause, fact, value, COALESCE(personne_id, groupe_id, canal_id, sujet_id, compte_id, "+
			"espace_id) AS ref FROM follow_condition ORDER BY rule_id, clause, id")
	if err != nil {
		return nil, err
	}
	conditions := map[int64][]core.FollowConditionRow{}
	for _, row := range stored {
		id := mustInt(row, "rule_id")
		conditions[id] = append(conditions[id], core.FollowConditionRow{
			Clause: mustInt(row, "clause"), Fact: core.FollowFact(rowString(row, "fact")),
			Text: rowString(row, "value"), ID: intPtr(row, "ref"),
		})
	}
	lines := make([]FollowLine, 0, len(rows))
	for _, row := range rows {
		line := followLineOf(row)
		rule := followRuleOfRow(row)
		rule.Conditions = core.FollowConditionsOfRows(conditions[line.ID])
		line.Rule = core.CompiledFollowRule(rule)
		lines = append(lines, line)
	}
	return lines, nil
}

// followLineByID reads one line as `follow list` shows it.
func followLineByID(ctx context.Context, c *sql.Conn, id int64) (FollowLine, error) {
	rows, err := rowMap(ctx, c, followRulesQuery+" WHERE f.id=?", id)
	if err != nil {
		return FollowLine{}, err
	}
	lines, err := withFollowConditions(ctx, c, rows)
	if err != nil || len(lines) == 0 {
		return FollowLine{}, err
	}
	return lines[0], nil
}

// orderFollowLines puts the active rules in their effective order, those that say nothing after them,
// then the removed ones; otherwise by id. Pure.
func orderFollowLines(lines []FollowLine) {
	group := func(l FollowLine) int {
		switch {
		case l.ValidTo != nil:
			return 2
		case len(l.Rule.When) == 0:
			return 1
		default:
			return 0
		}
	}
	slices.SortStableFunc(lines, func(a, b FollowLine) int { return cmp.Compare(a.ID, b.ID) })
	ranked := []core.FollowConditionRule{}
	for _, l := range lines {
		if group(l) == 0 {
			ranked = append(ranked, l.Rule)
		}
	}
	core.SortFollowConditionRules(ranked)
	position := map[int64]int{}
	for i, rule := range ranked {
		if rule.ID != nil {
			position[*rule.ID] = i
		}
	}
	slices.SortStableFunc(lines, func(a, b FollowLine) int {
		return cmp.Or(cmp.Compare(group(a), group(b)), cmp.Compare(position[a.ID], position[b.ID]))
	})
}
