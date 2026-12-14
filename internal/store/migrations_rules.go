// Migration 37: one kind of rule. Every decision and lesson of before becomes a rule (carryOverRules), its text kept
// to the letter, its scope or the people and topic of its log entry becoming its targets; decision and lecon stay,
// read-only. Kept apart from the other data migrations for its size.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
)

// migrate37Rules creates rule and rule_target, carries the decisions and lessons over, and makes their tables
// read-only.
func migrate37Rules(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	cols, err := tableColumns(ctx, c, "rule")
	if err != nil || len(cols) > 0 {
		return err
	}
	if err := execAll(ctx, c, sqlRule, sqlRuleTarget,
		"CREATE INDEX rule_target_rule ON rule_target (rule_id)",
		"CREATE UNIQUE INDEX rule_origine ON rule (origine_table, origine_id) WHERE origine_id IS NOT NULL"); err != nil {
		return err
	}
	decisions, lessons, err := readDecisionsAndLessons(ctx, c)
	if err != nil {
		return err
	}
	logs, err := readLogTargets(ctx, c)
	if err != nil {
		return err
	}
	existing := map[string]map[string]bool{}
	for axis, table := range ruleAxisTables {
		ids := map[string]bool{}
		if err := eachRow(ctx, c, "SELECT id FROM "+table, func(scan scanFunc) error {
			var id any
			err := scan(&id)
			ids[valueKey(id)] = true
			return err
		}); err != nil {
			return err
		}
		existing[axis] = ids
	}
	var history []historyAfter
	if err := eachRow(ctx, c, "SELECT ligne_id, apres FROM historique WHERE table_nom='lecon' AND champ='obsolete' "+
		"ORDER BY id", func(scan scanFunc) error {
		var h historyAfter
		err := scan(&h.lineID, &h.after)
		history = append(history, h)
		return err
	}); err != nil {
		return err
	}
	rules := carryOverRules(decisions, lessons, replacedLessons(history), logs, existing)
	for _, r := range rules {
		if _, err := c.ExecContext(ctx, "INSERT INTO rule (id, cree_le, texte, source, parole_id, dite_le, ticket, "+
			"a_trier, retiree_le, origine_table, origine_id, categorie) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			r.number, r.createdAt, r.text, r.source, r.approvalID, r.saidAt, r.ticket, r.toSort, r.retiredAt,
			r.originTable, r.originID, r.category); err != nil {
			return fmt.Errorf("carry %s %d over as rule %d: %w", r.originTable, r.originID, r.number, err)
		}
		for _, t := range r.targets {
			if _, err := c.ExecContext(ctx, "INSERT INTO rule_target (rule_id, "+ruleColumns[t.axis]+") VALUES (?, ?)",
				r.number, t.id); err != nil {
				return fmt.Errorf("target of rule %d: %w", r.number, err)
			}
		}
	}
	for _, r := range rules {
		if r.replacedBy == nil {
			continue
		}
		if _, err := c.ExecContext(ctx, "UPDATE rule SET remplacee_par_id=? WHERE id=?", *r.replacedBy,
			r.number); err != nil {
			return fmt.Errorf("link rule %d to its replacement: %w", r.number, err)
		}
	}
	for _, table := range []string{"decision", "lecon"} {
		if err := readOnlyTriggers(ctx, c, table, table+" is read-only since migration 37: use rule"); err != nil {
			return err
		}
	}
	return nil
}

// readDecisionsAndLessons reads the decision and lecon rows migration 37 carries over, by id.
func readDecisionsAndLessons(ctx context.Context, c *sql.Conn) ([]decisionRow, []lessonRow, error) {
	var decisions []decisionRow
	err := eachRow(ctx, c, "SELECT id, cree_le, texte, categorie, portee_table, portee_id, parole_id, ticket, "+
		"dite_le, valide_au, remplace_id FROM decision ORDER BY id", func(scan scanFunc) error {
		var d decisionRow
		err := scan(&d.id, &d.createdAt, &d.text, &d.category, &d.scopeTable, &d.scopeID, &d.approvalID, &d.ticket,
			&d.saidAt, &d.validTo, &d.replacesID)
		decisions = append(decisions, d)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	var lessons []lessonRow
	err = eachRow(ctx, c, "SELECT id, cree_le, texte, categorie, journal_id, parole_id, statut, obsolete_le "+
		"FROM lecon ORDER BY id", func(scan scanFunc) error {
		var l lessonRow
		err := scan(&l.id, &l.createdAt, &l.text, &l.category, &l.logID, &l.approvalID, &l.status, &l.obsoleteAt)
		lessons = append(lessons, l)
		return err
	})
	return decisions, lessons, err
}

// readLogTargets reads, for every log entry, the people and topic a lesson written from it targets: the person and
// topic of the entry, then the people of journal_personne, in the order Python's dictionaries keep them.
func readLogTargets(ctx context.Context, c *sql.Conn) (map[string][]axisTargets, error) {
	logs := map[string][]axisTargets{}
	err := eachRow(ctx, c, "SELECT id, personne_id, sujet_id FROM journal ORDER BY id", func(scan scanFunc) error {
		var id, person, topic any
		if err := scan(&id, &person, &topic); err != nil {
			return err
		}
		targets := []axisTargets{}
		if person != nil {
			targets = append(targets, axisTargets{axis: "personne", ids: []any{person}})
		}
		if topic != nil {
			targets = append(targets, axisTargets{axis: "sujet", ids: []any{topic}})
		}
		logs[valueKey(id)] = targets
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = eachRow(ctx, c, "SELECT journal_id, personne_id FROM journal_personne ORDER BY id", func(scan scanFunc) error {
		var logID, person any
		if err := scan(&logID, &person); err != nil {
			return err
		}
		key := valueKey(logID)
		targets := logs[key]
		for i := range targets {
			if targets[i].axis == "personne" {
				targets[i].ids = append(targets[i].ids, person)
				logs[key] = targets
				return nil
			}
		}
		logs[key] = append(targets, axisTargets{axis: "personne", ids: []any{person}})
		return nil
	})
	return logs, err
}
