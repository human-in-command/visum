// Attaching a rule (ported from `cmd_rattacher` and `_poser_cibles` of `assistant/services_rule.py`): when it
// matters and what it concerns, replaced in one transaction, the move journaled as one readable line.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// RuleAttachView is a rule as `rule attach` starts from it: the rule, its axes in their stored order, and the
// line the journal will keep as the "before".
type RuleAttachView struct {
	Rule   core.StoredRule
	Axes   []core.RuleAxis
	Before string
}

// RuleAttachInput is what the transaction writes: the settled plan and the merged axes.
type RuleAttachInput struct {
	ID       int64
	Plan     core.RuleAttachPlan
	Axes     []core.RuleAxis
	Before   string
	ParoleID int64
	By       string
	Now      string
	Loc      *time.Location
	Tr       *core.Translator
}

// RuleAttachResult is the rule after the move and the two journal lines.
type RuleAttachResult struct {
	Rule   RuleLine
	Before string
	After  string
}

// ruleAttachmentOf is `_rattachement` of a loaded rule.
func ruleAttachmentOf(entry loadedRule, loc *time.Location) string {
	axes := make([]core.RuleAxisNames, 0, len(entry.axisOrder))
	for _, axis := range entry.axisOrder {
		axes = append(axes, core.RuleAxisNames{Axis: ruleTargetAxisEnglish(axis), Names: entry.rule.Names[axis]})
	}
	ends := ""
	if at := localPtr(entry.rule.EndsAt, loc); at != nil {
		ends = *at
	}
	return core.RuleAttachmentLine(entry.rule.Moments, axes, ends, entry.rule.Rank, entry.rule.ToSort)
}

// ruleAxesOf lists the axes of a loaded rule in their stored order.
func ruleAxesOf(entry loadedRule) []core.RuleAxis {
	return core.RuleAxesInOrder(entry.rule.Targets, entry.axisOrder)
}

// RuleAttachView reads the rule `rule attach` starts from; `ErrRuleNotFound` when the id is not there.
func (d *DB) RuleAttachView(ctx context.Context, id int64, loc *time.Location) (RuleAttachView, error) {
	var out RuleAttachView
	err := d.readConn(ctx, func(c *sql.Conn) error {
		loaded, err := loadRulesOnConn(ctx, c)
		if err != nil {
			return err
		}
		entry, ok := loadedRulesByID(loaded)[id]
		if !ok {
			return fmt.Errorf("%w: #%d", ErrRuleNotFound, id)
		}
		out = RuleAttachView{Rule: entry.rule, Axes: ruleAxesOf(entry), Before: ruleAttachmentOf(entry, loc)}
		return nil
	})
	return out, err
}

// ResolveRuleSpace resolves a space reference (`cible` on `espace`): numeric id, slug, or name
// (matching the source-read filters via core.ResolveSpaceRef).
func (d *DB) ResolveRuleSpace(ctx context.Context, ref string) (int64, error) {
	var id int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT id, slug, nom, categorie, actif FROM espace ORDER BY id")
		if err != nil {
			return err
		}
		records := make([]core.SpaceRecord, 0, len(rows))
		for _, row := range rows {
			records = append(records, core.SpaceRecord{
				ID:       mustInt(row, "id"),
				Slug:     rowString(row, "slug"),
				Name:     rowString(row, "nom"),
				Category: rowString(row, "categorie"),
				Active:   mustInt(row, "actif") != 0,
			})
		}
		matched := core.ResolveSpaceRef(records, ref)
		candidates := make([]governanceEntity, 0, len(matched))
		for _, space := range matched {
			label := space.Name
			if label == "" {
				label = space.Slug
			}
			candidates = append(candidates, governanceEntity{ID: space.ID, Name: label})
		}
		picked, err := uniqueGovernanceEntity("espace", candidates, ref)
		if err != nil {
			return err
		}
		id = picked.ID
		return nil
	})
	return id, err
}

// pythonJSONStrings renders a list of texts the way Python's `json.dumps` does (`", "` between items).
func pythonJSONStrings(items []string) (string, error) {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		quoted, err := json.Marshal(item)
		if err != nil {
			return "", fmt.Errorf("encode the moment %q: %w", item, err)
		}
		parts = append(parts, string(quoted))
	}
	return "[" + strings.Join(parts, ", ") + "]", nil
}

// RuleAttach replaces the moments, end, rank and targets of a rule, clears its "to sort" mark, and journals the
// move under `rattachement` when the line changed.
func (d *DB) RuleAttach(ctx context.Context, in RuleAttachInput) (RuleAttachResult, error) {
	var out RuleAttachResult
	moments, err := pythonJSONStrings(in.Plan.Moments)
	if err != nil {
		return out, err
	}
	err = d.tx(ctx, func(c *sql.Conn) error {
		var ends, rank any
		if in.Plan.EndsAt != "" {
			ends = in.Plan.EndsAt
		}
		if in.Plan.Rank != nil {
			rank = *in.Plan.Rank
		}
		if _, err := c.ExecContext(ctx, "UPDATE rule SET moments=?, fin_le=?, rang=?, a_trier=0 WHERE id=?",
			moments, ends, rank, in.ID); err != nil {
			return fmt.Errorf("update rule #%d: %w", in.ID, err)
		}
		if _, err := c.ExecContext(ctx, "DELETE FROM rule_target WHERE rule_id=?", in.ID); err != nil {
			return fmt.Errorf("clear the targets of rule #%d: %w", in.ID, err)
		}
		if err := insertRuleTargets(ctx, c, in.ID, in.Axes); err != nil {
			return err
		}
		loaded, err := loadRulesOnConn(ctx, c)
		if err != nil {
			return err
		}
		entry, ok := loadedRulesByID(loaded)[in.ID]
		if !ok {
			return fmt.Errorf("%w: #%d", ErrRuleNotFound, in.ID)
		}
		after := ruleAttachmentOf(entry, in.Loc)
		if in.Before != after {
			if err := d.historizeOnConn(ctx, c, "rule", in.ID, "rattachement", in.Before, after, in.By, in.ParoleID); err != nil {
				return err
			}
		}
		out = RuleAttachResult{Rule: ruleLineOf(entry, in.Loc, in.Tr, nil), Before: in.Before, After: after}
		return nil
	})
	return out, err
}

// insertRuleTargets writes one `rule_target` row per value, axis by axis (`_poser_cibles`).
func insertRuleTargets(ctx context.Context, c *sql.Conn, ruleID int64, axes []core.RuleAxis) error {
	for _, axis := range axes {
		column, ok := core.RuleAxisColumns[axis.Axis]
		if !ok {
			return fmt.Errorf("unknown rule axis %q", axis.Axis)
		}
		values := make([]any, 0, axis.Len())
		for _, id := range axis.IDs {
			values = append(values, id)
		}
		for _, kind := range axis.Types {
			values = append(values, kind)
		}
		for _, value := range values {
			if _, err := c.ExecContext(ctx, "INSERT INTO rule_target (rule_id, "+column+") VALUES (?,?)",
				ruleID, value); err != nil {
				return fmt.Errorf("target rule #%d on %s: %w", ruleID, axis.Axis, err)
			}
		}
	}
	return nil
}
