// The topics of a client key's reach on the connection (#929): core.TopicInReach decides each once per installation,
// into a TEMP table that the two conditions read, one to name a topic and one to show it.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

const reachSubjectTable = "visum_reach_sujet"

// reachOwnTopics are the topics whose rules and notes the reach reads.
const reachOwnTopics = "(SELECT id FROM temp." + reachSubjectTable + " WHERE propre=1)"

// reachTopicCondition keeps a row of `sujet` the call may name, alias naming it in the query. Every lookup of a topic
// by what was typed takes it, so one the reach may not name answers as one that does not exist.
func (d *DB) reachTopicCondition(alias string) string {
	if d.reach == nil {
		return "1=1"
	}
	return alias + ".id IN (SELECT id FROM temp." + reachSubjectTable + ")"
}

// reachTopicListed keeps a row of `sujet` the call may be shown unasked.
func (d *DB) reachTopicListed(alias string) string {
	if d.reach == nil {
		return "1=1"
	}
	return alias + ".id IN (SELECT id FROM temp." + reachSubjectTable + " WHERE montre=1)"
}

// namedTopic cuts a query of `sujet` that already has a condition to the topics the call may name.
func (d *DB) namedTopic() string {
	return " AND " + d.reachTopicCondition("sujet")
}

// cutTopicsOnConn fills the table of the topics of the reach, once the messages are cut.
func (d *DB) cutTopicsOnConn(ctx context.Context, c *sql.Conn) error {
	attached := map[int64][]int64{}
	links, err := rowMap(ctx, c, "SELECT sujet_id, espace_id FROM main.sujet_espace")
	if err != nil {
		return fmt.Errorf("read the spaces of the topics: %w", err)
	}
	for _, row := range links {
		id := mustInt(row, "sujet_id")
		attached[id] = append(attached[id], mustInt(row, "espace_id"))
	}
	topics, err := rowMap(ctx, c, "SELECT s.id, EXISTS (SELECT 1 FROM temp.message m WHERE m.sujet_id=s.id AND "+
		unsealedMessageCondition("m")+") AS ici, EXISTS (SELECT 1 FROM main.message a WHERE a.sujet_id=s.id) AS pris "+
		"FROM main.sujet s")
	if err != nil {
		return fmt.Errorf("read the use of the topics: %w", err)
	}
	if _, err := c.ExecContext(ctx, "CREATE TEMP TABLE "+reachSubjectTable+
		" (id INTEGER PRIMARY KEY, montre INTEGER NOT NULL, propre INTEGER NOT NULL)"); err != nil {
		return fmt.Errorf("cut the topics to the reach: %w", err)
	}
	for _, row := range topics {
		id := mustInt(row, "id")
		access := core.TopicInReach(core.TopicFacts{Attached: attached[id], UsedHere: mustInt(row, "ici") != 0,
			Used: mustInt(row, "pris") != 0}, d.reach.Spaces)
		if !access.Named {
			continue
		}
		if _, err := c.ExecContext(ctx, "INSERT INTO temp."+reachSubjectTable+" (id, montre, propre) VALUES (?,?,?)",
			id, access.Listed, access.Own); err != nil {
			return fmt.Errorf("cut the topics to the reach: %w", err)
		}
	}
	return nil
}

// hiddenTopicsOnConn are the topics the key may not name, none without a reach.
func (d *DB) hiddenTopicsOnConn(ctx context.Context, c *sql.Conn) ([]int64, error) {
	if d.reach == nil {
		return nil, nil
	}
	rows, err := rowMap(ctx, c, "SELECT id FROM sujet WHERE NOT ("+d.reachTopicCondition("sujet")+")")
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, mustInt(row, "id"))
	}
	return ids, err
}

// cutHiddenRulesOnConn takes out of a proposal card the numbers of the matrix lines of the topics hidden to the key
// (#929): a proposal or a send stored under one keeps its number in the database.
func (d *DB) cutHiddenRulesOnConn(ctx context.Context, c *sql.Conn, card *ProposalShowResult) error {
	hidden, err := d.hiddenTopicsOnConn(ctx, c)
	if err != nil || len(hidden) == 0 {
		return err
	}
	rows, err := rowMap(ctx, c, "SELECT id, sujet_id FROM main.regle_mode WHERE sujet_id IS NOT NULL")
	lines := map[int64]bool{}
	for _, row := range rows {
		lines[mustInt(row, "id")] = slices.Contains(hidden, mustInt(row, "sujet_id"))
	}
	shown := func(id *int64) *int64 {
		if id == nil || lines[*id] {
			return nil
		}
		return id
	}
	card.Proposal.RuleID = shown(card.Proposal.RuleID)
	for i := range card.Sends {
		card.Sends[i].RuleID = shown(card.Sends[i].RuleID)
	}
	return err
}
