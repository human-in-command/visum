// The condition rows of follow rules (visum#806): the one query that loads rules with their rows, and
// the insert that writes them. Which fact goes in which column is decided here; what a rule means is in
// core.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// followRefColumns are the foreign-key columns of follow_condition, one per row-id fact.
var followRefColumns = map[core.FollowFact]string{
	core.FactPerson: "personne_id", core.FactGroup: "groupe_id", core.FactConversation: "canal_id",
	core.FactTopic: "sujet_id", core.FactAccount: "compte_id", core.FactSpace: "espace_id",
}

const activeFollowRulesQuery = `SELECT f.*, fc.clause AS cond_clause, fc.fact AS cond_fact, fc.value AS cond_value,
	COALESCE(fc.personne_id, fc.groupe_id, fc.canal_id, fc.sujet_id, fc.compte_id, fc.espace_id) AS cond_ref
	FROM follow_rule f LEFT JOIN follow_condition fc ON fc.rule_id=f.id
	WHERE f.valide_au IS NULL AND f.client_key_id IS ? ORDER BY f.id, fc.clause, fc.id`

// followRuleOfRow is the own line of a rule.
func followRuleOfRow(row map[string]any) core.FollowRule {
	rule := core.FollowRule{
		Axis: rowString(row, "axe"), Target: rowString(row, "cible"),
		PersonID: intPtr(row, "personne_id"), ConversationID: intPtr(row, "canal_id"),
		TopicID: intPtr(row, "sujet_id"), AccountID: intPtr(row, "compte_id"),
		Level: rowString(row, "niveau"), UrgencyRuleID: intPtr(row, "regle_urgence_id"),
		Priority: intPtr(row, "priorite"), Origin: rowString(row, "origine"),
	}
	if id, ok := mapInt(row, "id"); ok {
		rule.ID = &id
	}
	return rule
}

// followRulesOfRows gathers the joined rows of activeFollowRulesQuery, one rule per id. Pure.
func followRulesOfRows(rows []map[string]any) []core.FollowRule {
	rules := []core.FollowRule{}
	conditions := []core.FollowConditionRow{}
	flush := func() {
		if len(rules) > 0 {
			rules[len(rules)-1].Conditions = core.FollowConditionsOfRows(conditions)
		}
		conditions = nil
	}
	for _, row := range rows {
		rule := followRuleOfRow(row)
		if len(rules) == 0 || rule.ID == nil || *rules[len(rules)-1].ID != *rule.ID {
			flush()
			rules = append(rules, rule)
		}
		if fact, ok := mapText(row, "cond_fact"); ok {
			conditions = append(conditions, core.FollowConditionRow{
				Clause: mustInt(row, "cond_clause"), Fact: core.FollowFact(fact),
				Text: rowString(row, "cond_value"), ID: intPtr(row, "cond_ref"),
			})
		}
	}
	flush()
	return rules
}

// loadActiveFollowRules reads the active rules common to every agent, with their conditions, in one query.
func loadActiveFollowRules(ctx context.Context, c *sql.Conn) ([]core.FollowRule, error) {
	return loadKeyFollowRules(ctx, c, 0)
}

// loadKeyFollowRules reads the active rules of one client key (visum#961), the common ones when keyID is 0.
func loadKeyFollowRules(ctx context.Context, c *sql.Conn, keyID int64) ([]core.FollowRule, error) {
	rows, err := rowMap(ctx, c, activeFollowRulesQuery, nullInt64(keyID))
	if err != nil {
		return nil, err
	}
	return followRulesOfRows(rows), nil
}

func insertFollowConditions(ctx context.Context, c *sql.Conn, ruleID int64, rows []core.FollowConditionRow) error {
	for _, row := range rows {
		var value any
		column := "value"
		if row.ID != nil {
			name, ok := followRefColumns[row.Fact]
			if !ok {
				return fmt.Errorf("fact %s holds no row id", row.Fact)
			}
			column, value = name, *row.ID
		} else {
			value = row.Text
		}
		if _, err := c.ExecContext(ctx,
			"INSERT INTO follow_condition (rule_id, clause, fact, "+column+") VALUES (?,?,?,?)",
			ruleID, row.Clause, string(row.Fact), value); err != nil {
			return fmt.Errorf("insert into follow_condition: %w", err)
		}
	}
	return nil
}
