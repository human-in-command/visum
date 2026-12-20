// The briefing blocks `message qualify` answers after a write (ported from `_a_savoir_qualifie` in
// `assistant/services_etat.py` and from `regles_du_moment_compactes`, `agent_du_sujet`, `reste_a_faire`
// and `tracer` of `assistant/services_brief.py`): the rules of the topic just set and the agent of its
// project, the closing rules and what is left to do when the message is settled, and the trace of the rules
// shown. A part that cannot be read leaves a warning, never a failure: the write is already done.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// QualifyBlocksInput says which blocks the gesture earns.
type QualifyBlocksInput struct {
	Message    QualifyMessage // the message as the write left it
	TopicGiven bool           // `--topic` stood
	Status     string         // the status asked for, "" when none
	Compact    bool           // the general rules fold into one line of ids
	Now        string
	Location   *time.Location
	Tr         *core.Translator
}

// QualifyBlocks are the briefing blocks of one `message qualify`.
type QualifyBlocks struct {
	TopicRules   []BriefRuleLine
	ClosingRules []BriefRuleLine
	GeneralIDs   []int64
	AgentRepo    string
	Agent        *core.RoutingAgentOut
	OtherAgents  []core.RoutingAgentOut
	WhatIsLeft   string
	Warnings     []string
}

// QualifyBlocks reads the blocks and traces the rules they showed.
func (d *DB) QualifyBlocks(ctx context.Context, in QualifyBlocksInput) QualifyBlocks {
	var out QualifyBlocks
	var trace []ruleTraceEntry
	warn := func(part string, err error) {
		out.Warnings = append(out.Warnings, briefPartMissingWarning(in.Tr, part, err))
	}
	if in.TopicGiven && in.Message.TopicID != nil {
		rules, general, shown, err := d.qualifyRules(ctx, in, []string{"message_received", "writing"}, true)
		if err != nil {
			warn("regles", err)
		} else {
			out.TopicRules, trace = rules, append(trace, shown...)
			out.GeneralIDs = append(out.GeneralIDs, general...)
		}
		var rerr error
		if out.AgentRepo, out.Agent, out.OtherAgents, rerr = d.qualifyAgent(ctx, *in.Message.TopicID); rerr != nil {
			warn("agent_projet", rerr)
		}
	}
	if in.Status == "clos" || in.Status == "ignore" { //nolint:misspell // stored status values, shared with Python
		rules, general, shown, err := d.qualifyRules(ctx, in, []string{"closing"}, false)
		if err != nil {
			warn("regles", err)
		} else {
			out.ClosingRules, trace = rules, append(trace, shown...)
			out.GeneralIDs = append(out.GeneralIDs, general...)
		}
	}
	if in.Status == "clos" { //nolint:misspell // stored status value, shared with Python
		line, err := d.qualifyWhatIsLeft(ctx, in)
		if err != nil {
			warn("reste_a_faire", err)
		}
		out.WhatIsLeft = line
	}
	if len(trace) > 0 {
		if err := d.traceRulesShown(ctx, trace, in.Now); err != nil {
			warn("regles", err)
		}
	}
	return out
}

// qualifyRules is `regles_du_moment_compactes` for the one message: the rules of these moments (only those
// attached to a topic when keepTopic), the general ones folded into their ids when compact, and the trace of
// every rule shown.
func (d *DB) qualifyRules(ctx context.Context, in QualifyBlocksInput, moments []string,
	keepTopic bool) ([]BriefRuleLine, []int64, []ruleTraceEntry, error) {
	var lines []BriefRuleLine
	var general []int64
	var trace []ruleTraceEntry
	err := d.readConn(ctx, func(c *sql.Conn) error {
		loaded, err := loadRulesOnConn(ctx, c)
		if err != nil {
			return err
		}
		target, err := qualifyRuleTargets(ctx, c, in.Message)
		if err != nil {
			return err
		}
		shown, _ := core.RulesToShow(storedRulesOf(loaded), moments, target, in.Now, core.ToKnowMaxGeneral)
		kept := []core.RuleMoment{}
		for _, pair := range shown {
			if !keepTopic || len(pair.Rule.Targets.Topic) > 0 {
				kept = append(kept, pair)
				trace = append(trace, ruleTraceEntry{ruleID: pair.Rule.ID, moment: pair.Moment})
			}
		}
		if in.Compact {
			kept, general = core.SplitGeneralRules(kept)
		}
		for _, pair := range kept {
			lines = append(lines, BriefRuleLine{ID: pair.Rule.ID, Text: pair.Rule.Text, ToSort: pair.Rule.ToSort,
				EndsAt: localPtr(pair.Rule.EndsAt, in.Location)})
		}
		return nil
	})
	return lines, general, trace, err
}

// qualifyRuleTargets is `contexte_regles` for the message: its author and their groups, its conversation, its
// topic, its case and itself.
func qualifyRuleTargets(ctx context.Context, c *sql.Conn, m QualifyMessage) (core.RuleTargetSet, error) {
	row, channels, err := qualifySituation(ctx, c, m.ID)
	if err != nil {
		return core.RuleTargetSet{}, err
	}
	return wakeupRuleContextOnConn(ctx, c, row, channels)
}

func qualifySituation(ctx context.Context, c *sql.Conn, id int64) (map[string]any, map[int64]map[string]any, error) {
	row, err := oneRow(ctx, c, "SELECT * FROM message WHERE id=?", id)
	if err != nil || row == nil {
		return nil, nil, err
	}
	channelRows, err := rowMap(ctx, c, "SELECT * FROM canal")
	if err != nil {
		return nil, nil, err
	}
	channels := make(map[int64]map[string]any, len(channelRows))
	for _, ch := range channelRows {
		channels[mustInt(ch, "id")] = ch
	}
	return row, channels, nil
}

// qualifyWhatIsLeft is `reste_a_faire` for the one message.
func (d *DB) qualifyWhatIsLeft(ctx context.Context, in QualifyBlocksInput) (string, error) {
	var line string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, rerr := oneRow(ctx, c, "SELECT * FROM message WHERE id=?", in.Message.ID)
		if rerr != nil || row == nil {
			return rerr
		}
		line, rerr = whatIsLeftOnConn(ctx, c, []map[string]any{row}, in.Tr)
		return rerr
	})
	return line, err
}

// qualifyAgent is `agent_du_sujet`: the first repository of the topic that has an agent, from the database only.
func (d *DB) qualifyAgent(ctx context.Context, topicID int64) (string, *core.RoutingAgentOut, []core.RoutingAgentOut, error) {
	var repo string
	var agent *core.RoutingAgentOut
	var others []core.RoutingAgentOut
	err := d.readConn(ctx, func(c *sql.Conn) error {
		links, err := topicRepoLinksOnConn(ctx, c)
		if err != nil {
			return err
		}
		machines, err := routingMachinesOnConn(ctx, c, nil)
		if err != nil {
			return err
		}
		agents, err := routingAgentsOnConn(ctx, c, nil)
		if err != nil {
			return err
		}
		for _, candidate := range core.CrossCandidates(nil, links, machines, agents, &topicID) {
			if candidate.Agent != nil {
				repo, agent, others = candidate.Repo, candidate.Agent, slices.Clone(candidate.OtherAgents)
				return nil
			}
		}
		return nil
	})
	return repo, agent, others, err
}
