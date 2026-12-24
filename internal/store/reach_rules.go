// The owner's rules and notes under a client key's reach (#910), on top of the people cut of reach_memory.go and for
// every command: whatever reads a rule or a note finds only the seen ones, so a hidden one answers as one that does
// not exist. Which rule is seen is decided in Go (core.RuleInReach) once per installation, into TEMP tables of ids
// the views read; until they are filled the views show nothing. A note is seen when its object is.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const (
	reachRuleTable   = "visum_reach_regle"
	reachTargetTable = "visum_reach_cible"
)

// reachTopicFiled keeps a topic a message in reach is filed under.
const reachTopicFiled = "(SELECT sujet_id FROM temp.message WHERE sujet_id IS NOT NULL)"

// reachNoteObjects says, for each object a note may be about (core.ScopeTables), when the reach shows it.
var reachNoteObjects = []struct{ table, seen string }{
	{"personne", "+t.objet_id IN " + reachPeople},
	{"dossier", "+t.objet_id IN (SELECT dossier_id FROM temp.message WHERE dossier_id IS NOT NULL)"},
	{"sujet", "+t.objet_id IN " + reachTopicFiled},
	{"message", "+t.objet_id IN (SELECT id FROM temp.message)"},
	{"canal", "+t.objet_id IN " + reachChannels},
	{"piece", "+t.objet_id IN (SELECT id FROM temp.piece)"},
}

// reachNoteCondition keeps a note about an object the reach shows; a note about nothing, or about an object of a
// kind not listed, is left out. Pure.
func reachNoteCondition() string {
	parts := make([]string, len(reachNoteObjects))
	for i, o := range reachNoteObjects {
		parts[i] = "(t.objet_table='" + o.table + "' AND " + o.seen + ")"
	}
	return strings.Join(parts, " OR ")
}

// reachRuleViews are the rules, their targets and the notes, shadowed for every command of a key with a reach.
func reachRuleViews() []reachView {
	return []reachView{
		{"rule", "+t.id IN (SELECT id FROM temp." + reachRuleTable + ")"},
		{"rule_target", "+t.id IN (SELECT id FROM temp." + reachTargetTable + ")"},
		{"note", reachNoteCondition()},
	}
}

// reachRuleStatements cut the rules and notes, once the people are cut. Pure.
func reachRuleStatements() []string {
	stmts := []string{"CREATE TEMP TABLE " + reachRuleTable + " (id INTEGER PRIMARY KEY)",
		"CREATE TEMP TABLE " + reachTargetTable + " (id INTEGER PRIMARY KEY)"}
	for _, v := range reachRuleViews() {
		stmts = append(stmts, v.create())
	}
	return stmts
}

// reachSeenTargetsOnConn reads what of the rule targets the installed cut shows. A group is shown by a current member
// in reach other than the owner, who is in every reach and would show every group they belong to.
func (d *DB) reachSeenTargetsOnConn(ctx context.Context, c *sql.Conn) (core.RuleTargetSet, error) {
	seen := core.RuleTargetSet{Account: core.SortedIDs(d.reach.Accounts), Space: core.SortedIDs(d.reach.Spaces)}
	for _, axis := range []struct {
		into  *[]int64
		query string
	}{
		{&seen.Discussion, "SELECT id FROM temp." + reachChannelTable},
		{&seen.Person, "SELECT id FROM temp." + reachPersonTable},
		{&seen.Group, "SELECT DISTINCT groupe_id FROM main.groupe_membre WHERE valide_au IS NULL AND personne_id IN " +
			reachPeople + " AND personne_id NOT IN (SELECT id FROM main.personne WHERE est_titulaire=1)"},
		// each topic and case a rule names is looked up on its own, which stops at the first message in reach
		{&seen.Topic, "SELECT t.sujet_id FROM (SELECT DISTINCT sujet_id FROM main.rule_target WHERE sujet_id IS NOT NULL) t " +
			"WHERE EXISTS (SELECT 1 FROM temp.message m WHERE m.sujet_id=t.sujet_id)"},
		{&seen.Case, "SELECT t.dossier_id FROM (SELECT DISTINCT dossier_id FROM main.rule_target WHERE dossier_id " +
			"IS NOT NULL) t WHERE EXISTS (SELECT 1 FROM temp.message m WHERE m.dossier_id=t.dossier_id)"},
		{&seen.Message, "SELECT DISTINCT t.message_id FROM main.rule_target t JOIN temp.message m ON m.id=t.message_id"},
	} {
		err := eachRow(ctx, c, axis.query, func(scan scanFunc) error {
			var id int64
			if err := scan(&id); err != nil {
				return err
			}
			*axis.into = append(*axis.into, id)
			return nil
		})
		if err != nil {
			return core.RuleTargetSet{}, err
		}
	}
	return seen, nil
}

// cutRulesOnConn fills the tables of the seen rules and of the targets they show.
func (d *DB) cutRulesOnConn(ctx context.Context, c *sql.Conn) error {
	seen, err := d.reachSeenTargetsOnConn(ctx, c)
	if err != nil {
		return fmt.Errorf("read what the reach shows of the rule targets: %w", err)
	}
	ruleRows, err := rowMap(ctx, c, "SELECT id FROM main.rule")
	if err != nil {
		return fmt.Errorf("read the rules of the reach: %w", err)
	}
	targetRows, err := rowMap(ctx, c, "SELECT * FROM main.rule_target ORDER BY id")
	if err != nil {
		return fmt.Errorf("read the rule targets of the reach: %w", err)
	}
	byRule := map[int64][]map[string]any{}
	for _, row := range targetRows {
		byRule[mustInt(row, "rule_id")] = append(byRule[mustInt(row, "rule_id")], row)
	}
	rules, targets := []int64{}, []int64{}
	for _, row := range ruleRows {
		id := mustInt(row, "id")
		shown, ok := reachShownTargets(byRule[id], seen)
		if ok {
			rules = append(rules, id)
			targets = append(targets, shown...)
		}
	}
	for _, stmt := range append(idInserts(reachRuleTable, rules), idInserts(reachTargetTable, targets)...) {
		if _, err := c.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("cut the rules to the reach: %w", err)
		}
	}
	return nil
}

// reachShownTargets decides one rule from its target rows: whether the reach sees it, and the ids of the rows it
// shows. A row that names no known kind of target hides its rule. Pure.
func reachShownTargets(rows []map[string]any, seen core.RuleTargetSet) ([]int64, bool) {
	all := loadedRule{rule: core.StoredRule{Names: map[string][]string{}}}
	own := make([]core.RuleTargetSet, len(rows))
	for i, row := range rows {
		one := loadedRule{rule: core.StoredRule{Names: map[string][]string{}}}
		appendRuleTarget(&one, row)
		if len(core.RuleFilledAxes(one.rule.Targets)) == 0 {
			return nil, false
		}
		own[i] = one.rule.Targets
		appendRuleTarget(&all, row)
	}
	kept, ok := core.RuleInReach(all.rule.Targets, seen)
	if !ok {
		return nil, false
	}
	shown := []int64{}
	for i, row := range rows {
		if _, ok := core.RuleInReach(own[i], kept); !ok {
			continue
		}
		// a conversation type has no id to compare: its row stays with its rule
		shown = append(shown, mustInt(row, "id"))
	}
	return shown, true
}

// NamedRuleTopics are the topics a rule list may be asked about by name or number: under a reach, those the call may
// name (namedTopic), so that one carried only out of reach answers as one that does not exist.
func (d *DB) NamedRuleTopics(ctx context.Context, topics []TopicLine) ([]TopicLine, error) {
	if d.reach == nil {
		return topics, nil
	}
	named := []TopicLine{}
	for _, topic := range topics {
		found, err := d.countsSome(ctx, "SELECT COUNT(*) FROM sujet WHERE id=?"+d.namedTopic(), topic.ID)
		if err != nil {
			return nil, err
		}
		if found {
			named = append(named, topic)
		}
	}
	return named, nil
}

// ReachNamesGroup says a key may name this group: under a reach, one the reach shows a current member of other than
// the owner, the groups whose rules it sees.
func (d *DB) ReachNamesGroup(ctx context.Context, groupID int64) (bool, error) {
	if d.reach == nil {
		return true, nil
	}
	return d.countsSome(ctx, "SELECT COUNT(*) FROM groupe_membre WHERE groupe_id=? AND valide_au IS NULL AND "+
		"personne_id IN "+reachPeople+" AND personne_id NOT IN "+
		"(SELECT id FROM main.personne WHERE est_titulaire=1)", groupID)
}
