// Migration 54 (visum#806): follow rules get typed conditions, one row per fact value, and an optional
// priority. Every existing rule, active or closed, gets its single fact as clause 0; its own line is
// left as it was, so that what reads it still does. A `keyword` row is kept and never matches.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

func init() { registerMigration(54, migrate54FollowConditions) }

// The axes of migration 30, and the ones added for the anchors a one-axis rule never had.
const (
	followAxesBefore = "'source_type')"
	followAxesAfter  = "'source_type','group','space','qualifier')"
)

const sqlFollowCondition = `CREATE TABLE follow_condition (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  rule_id INTEGER NOT NULL REFERENCES follow_rule(id), clause INTEGER NOT NULL CHECK (clause >= 0),
  fact TEXT NOT NULL, value TEXT, personne_id INTEGER REFERENCES personne(id),
  groupe_id INTEGER REFERENCES groupe(id), canal_id INTEGER REFERENCES canal(id),
  sujet_id INTEGER REFERENCES sujet(id), compte_id INTEGER, espace_id INTEGER REFERENCES espace(id)
)`

// migrate54FollowConditions adds the priority, widens the axes and fills the condition table once.
func migrate54FollowConditions(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	if err := addColumn("follow_rule", "priorite", "ALTER TABLE follow_rule ADD COLUMN priorite INTEGER")(ctx, c, nil); err != nil {
		return err
	}
	if err := widenFollowAxes(ctx, c); err != nil {
		return err
	}
	cols, err := tableColumns(ctx, c, "follow_condition")
	if err != nil || len(cols) > 0 {
		return err
	}
	if err := execAll(ctx, c, sqlFollowCondition); err != nil {
		return err
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM follow_rule ORDER BY id")
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := insertFollowConditions(ctx, c, mustInt(row, "id"), migratedFollowRows(followRuleOfRow(row))); err != nil {
			return fmt.Errorf("conditions of follow rule %d: %w", mustInt(row, "id"), err)
		}
	}
	return nil
}

// widenFollowAxes makes follow_rule again with the wider CHECK. The new table takes the old name only
// once the old one is gone: renaming the old one away would move the references of `message` with it.
func widenFollowAxes(ctx context.Context, c *sql.Conn) error {
	old, err := tableSQL(ctx, c, "follow_rule")
	if err != nil || strings.Contains(old, followAxesAfter) {
		return err
	}
	open := strings.Index(old, "(")
	if open < 0 || !strings.Contains(old, followAxesBefore) {
		return fmt.Errorf("follow_rule has an unexpected shape, left as it is")
	}
	created := "CREATE TABLE follow_rule_new " + strings.Replace(old[open:], followAxesBefore, followAxesAfter, 1)
	return execAll(ctx, c, created,
		"INSERT INTO follow_rule_new SELECT * FROM follow_rule",
		"DROP TABLE follow_rule",
		"ALTER TABLE follow_rule_new RENAME TO follow_rule",
		"CREATE INDEX follow_rule_actives ON follow_rule (valide_au, axe)")
}

// migratedFollowRows are the condition rows of a rule written before the conditions: its one fact. A
// `keyword` rule keeps its words as a fact nothing carries; a rule that touched nothing gets no row. Pure.
func migratedFollowRows(rule core.FollowRule) []core.FollowConditionRow {
	if rule.Axis == "keyword" {
		return []core.FollowConditionRow{{Fact: "keyword", Text: rule.Target}}
	}
	converted, ok := core.FollowConditionRuleOf(rule)
	if !ok {
		return nil
	}
	return core.FollowConditionRows(converted)
}
