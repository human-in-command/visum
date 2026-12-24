// Reading rules (ported from `cmd_lister` and `cmd_voir` of `assistant/services_rule.py`): `rule list`
// with its filters and cutoff, and `rule show` with its origin, the rules it replaced and its trace.
// Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// RuleListOptions is the read of `rule list`. NowISO decides which rules stand; Targets carries the
// already-resolved target filters (the router resolves the references); Limit nil lists all.
type RuleListOptions struct {
	NowISO     string
	All        bool
	ToSortOnly bool
	Moments    []string
	Targets    core.RuleTargetSet
	Limit      *int
	Location   *time.Location
	Warn       func(string)
	Translator *core.Translator
}

// RuleListResult is the answer of `rule list`, newest first, with its cutoff summary.
type RuleListResult struct {
	Rules     []RuleLine `json:"rules"`
	Total     int        `json:"total"`
	Truncated bool       `json:"truncated"`
}

// ruleListMatches is the `cmd_lister` filter over one loaded rule.
func ruleListMatches(rule core.StoredRule, opts RuleListOptions) bool {
	if !opts.All && !core.RuleIsActive(rule, opts.NowISO) {
		return false
	}
	if opts.ToSortOnly && !rule.ToSort {
		return false
	}
	if len(opts.Moments) > 0 {
		common := false
		for _, moment := range rule.Moments {
			if containsString(opts.Moments, moment) {
				common = true
				break
			}
		}
		if !common {
			return false
		}
	}
	for _, axis := range core.RuleFilledAxes(opts.Targets) {
		if !core.RuleTargetAxisIntersects(opts.Targets, rule.Targets, axis) {
			return false
		}
	}
	return true
}

// RuleList is `rule list` (cmd_lister): newest first, cut by the shared list cutoff.
func (d *DB) RuleList(ctx context.Context, opts RuleListOptions) (RuleListResult, error) {
	result := RuleListResult{Rules: []RuleLine{}}
	var loaded []loadedRule
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		loaded, err = loadRulesOnConn(ctx, c)
		return err
	})
	if err != nil {
		return RuleListResult{}, err
	}
	filtered := []loadedRule{}
	for _, entry := range loaded {
		if ruleListMatches(entry.rule, opts) {
			filtered = append(filtered, entry)
		}
	}
	// Newest first: the loader order reversed.
	for i, j := 0, len(filtered)-1; i < j; i, j = i+1, j-1 {
		filtered[i], filtered[j] = filtered[j], filtered[i]
	}
	limit := core.ListLimit(opts.Limit, nil)
	shown := filtered
	if limit > 0 && len(filtered) > limit {
		shown = filtered[:limit]
	}
	info := core.TruncationSummary(len(shown), len(filtered))
	if info.Truncated && opts.Warn != nil {
		opts.Warn(core.TruncationNotice(len(shown), info))
	}
	result.Rules = ruleLinesOf(shown, loaded, opts.Location, opts.Translator)
	result.Total = info.Total
	result.Truncated = info.Truncated
	return result, nil
}

// RuleOrigin is where a rule of the migration of before came from, as it still stands in the database.
type RuleOrigin struct {
	Table string  `json:"table"`
	ID    int64   `json:"id"`
	Text  *string `json:"text"`
}

// RuleAncestryLine is one rule a shown rule replaced, as `rule show` lists it.
type RuleAncestryLine struct {
	ID          int64              `json:"id"`
	Text        string             `json:"text"`
	Source      string             `json:"source"`
	WithdrawnAt *string            `json:"withdrawn_at"`
	Approval    *string            `json:"approval"`
	Citation    *string            `json:"citation,omitempty"`
	Origin      *RuleOrigin        `json:"origin,omitempty"`
	Replaced    []RuleAncestryLine `json:"replaced,omitempty"`
}

// RuleTraceLine is one `historique` line of a rule's trace.
type RuleTraceLine struct {
	At     *string `json:"at"`
	Field  string  `json:"field"`
	Before *string `json:"before"`
	After  *string `json:"after"`
	By     string  `json:"by"`
}

// RuleShowResult is the answer of `rule show`.
type RuleShowResult struct {
	RuleLine
	At       *string            `json:"at"`
	Origin   *RuleOrigin        `json:"origin,omitempty"`
	Replaced []RuleAncestryLine `json:"replaced,omitempty"`
	Trace    []RuleTraceLine    `json:"trace,omitempty"`
}

// ruleOriginOf is `_origine`: the decision or lesson row a carried-over rule came from. The table is
// one of the two the schema allows; anything else reads as no origin rather than reaching the SQL.
func ruleOriginOf(ctx context.Context, c *sql.Conn, rule core.StoredRule) (*RuleOrigin, error) {
	if rule.OriginTable == "" || rule.OriginID == nil {
		return nil, nil
	}
	if rule.OriginTable != "decision" && rule.OriginTable != "lecon" { //nolint:misspell // stored origin tables, shared with Python
		return &RuleOrigin{Table: rule.OriginTable, ID: *rule.OriginID}, nil
	}
	row, err := oneRow(ctx, c, "SELECT texte FROM "+rule.OriginTable+" WHERE id=?", *rule.OriginID)
	if err != nil {
		return nil, err
	}
	origin := &RuleOrigin{Table: rule.OriginTable, ID: *rule.OriginID}
	if row != nil {
		origin.Text = textPtr(row, "texte")
	}
	return origin, nil
}

// ruleAncestryLinesOf is `_ascendance` over core ancestry nodes.
func ruleAncestryLinesOf(ctx context.Context, c *sql.Conn, nodes []core.RuleAncestryNode, byID map[int64]loadedRule, loc *time.Location, tr *core.Translator) ([]RuleAncestryLine, error) {
	out := []RuleAncestryLine{}
	for _, node := range nodes {
		entry, ok := byID[node.Rule.ID]
		if !ok {
			continue
		}
		line := RuleAncestryLine{
			ID: node.Rule.ID, Text: node.Rule.Text, Source: node.Rule.Source,
			WithdrawnAt: localPtr(node.Rule.WithdrawnAt, loc),
			Approval:    ruleApprovalLabel(entry, tr),
		}
		if entry.citation != nil && *entry.citation != "" {
			line.Citation = entry.citation
		}
		origin, err := ruleOriginOf(ctx, c, node.Rule)
		if err != nil {
			return nil, err
		}
		line.Origin = origin
		if len(node.Replaced) > 0 {
			nested, err := ruleAncestryLinesOf(ctx, c, node.Replaced, byID, loc, tr)
			if err != nil {
				return nil, err
			}
			line.Replaced = nested
		}
		out = append(out, line)
	}
	return out, nil
}

// RuleShow is `rule show` (cmd_voir).
func (d *DB) RuleShow(ctx context.Context, id int64, loc *time.Location, tr *core.Translator) (RuleShowResult, error) {
	var result RuleShowResult
	err := d.readConn(ctx, func(c *sql.Conn) error {
		loaded, err := loadRulesOnConn(ctx, c)
		if err != nil {
			return err
		}
		byID := loadedRulesByID(loaded)
		entry, ok := byID[id]
		if !ok {
			return fmt.Errorf("%w: #%d", ErrRuleNotFound, id)
		}
		result = RuleShowResult{RuleLine: ruleLineOf(entry, loc, tr, nil)}
		result.At = localPtr(entry.rule.CreatedAt, loc)
		if origin, err := ruleOriginOf(ctx, c, entry.rule); err != nil {
			return err
		} else {
			result.Origin = origin
		}
		nodes := core.RuleAncestry(id, storedRulesOf(loaded))
		if len(nodes) > 0 {
			lines, err := ruleAncestryLinesOf(ctx, c, nodes, byID, loc, tr)
			if err != nil {
				return err
			}
			result.Replaced = lines
		}
		// the history of a rule may name targets and rules a reach does not show: a key with one reads the rule alone
		if d.reach != nil {
			result.Origin = nil
			dropRuleOrigins(result.Replaced)
			return nil
		}
		traceRows, err := rowMap(ctx, c,
			"SELECT le, champ, avant, apres, par FROM historique WHERE table_nom='rule' AND ligne_id=? "+
				"AND (champ IN ('rattachement','retiree') OR (champ='source' AND avant IS NOT NULL)) ORDER BY id", id)
		if err != nil {
			return err
		}
		translator := ruleTranslator(tr)
		for _, row := range traceRows {
			line := RuleTraceLine{
				At: localPtr(rowString(row, "le"), loc), Field: rowString(row, "champ"),
				Before: textPtr(row, "avant"), After: textPtr(row, "apres"), By: rowString(row, "par"),
			}
			if line.Field == "source" {
				if line.Before != nil {
					translated := translator.Value(*line.Before)
					line.Before = &translated
				}
				if line.After != nil {
					translated := translator.Value(*line.After)
					line.After = &translated
				}
			}
			result.Trace = append(result.Trace, line)
		}
		return nil
	})
	if err != nil {
		return RuleShowResult{}, err
	}
	return result, nil
}

// dropRuleOrigins removes the origin of every replaced rule.
func dropRuleOrigins(lines []RuleAncestryLine) {
	for i := range lines {
		lines[i].Origin = nil
		dropRuleOrigins(lines[i].Replaced)
	}
}
