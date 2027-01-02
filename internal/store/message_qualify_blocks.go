// A part that cannot be read leaves a warning, never a failure: the write is already done.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type QualifyBlocksInput struct {
	Message    QualifyMessage
	TopicGiven bool
	Status     string // the status asked for, "" when none
	Compact    bool
	Now        string
	Location   *time.Location
	Tr         *core.Translator
}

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
			lines = append(lines, briefRuleLineOf(pair.Rule, in.Location))
		}
		return nil
	})
	return lines, general, trace, err
}

const lookupChunkSize = 500

type wakeupChannelInfo struct {
	channelType string
	accountID   *int64
	spaceID     *int64
}

func wakeupChannelInfoOf(ctype sql.NullString, accID, spaceID sql.NullInt64) wakeupChannelInfo {
	info := wakeupChannelInfo{channelType: ctype.String}
	if accID.Valid {
		v := accID.Int64
		info.accountID = &v
	}
	if spaceID.Valid {
		v := spaceID.Int64
		info.spaceID = &v
	}
	return info
}

func distinctRowIntIDs(rows []map[string]any, key string) []int64 {
	if len(rows) == 0 {
		return nil
	}
	seen := make(map[int64]bool, len(rows))
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		id := intPtr(row, key)
		if id == nil || seen[*id] {
			continue
		}
		seen[*id] = true
		ids = append(ids, *id)
	}
	return ids
}

func queryIntChunks(ctx context.Context, c *sql.Conn, ids []int64, prefix, suffix string,
	scan func(*sql.Rows) error) error {
	for _, chunk := range core.ChunkSlice(ids, lookupChunkSize) {
		if err := queryIntChunk(ctx, c, chunk, prefix, suffix, scan); err != nil {
			return err
		}
	}
	return nil
}

func queryIntChunk(ctx context.Context, c *sql.Conn, chunk []int64, prefix, suffix string,
	scan func(*sql.Rows) error) (err error) {
	rows, err := c.QueryContext(ctx, prefix+placeHolders(len(chunk))+suffix, intArgs(chunk)...)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		if scanErr := scan(rows); scanErr != nil {
			return scanErr
		}
	}
	return rows.Err()
}

func queryIntNullIntMap(ctx context.Context, c *sql.Conn, ids []int64, prefix, suffix string) (map[int64]*int64, error) {
	out := make(map[int64]*int64, len(ids))
	err := queryIntChunks(ctx, c, ids, prefix, suffix, func(rows *sql.Rows) error {
		var id int64
		var value sql.NullInt64
		if err := rows.Scan(&id, &value); err != nil {
			return err
		}
		if value.Valid {
			v := value.Int64
			out[id] = &v
		}
		return nil
	})
	return out, err
}

func queryIntTextMap(ctx context.Context, c *sql.Conn, ids []int64, prefix, suffix string) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	err := queryIntChunks(ctx, c, ids, prefix, suffix, func(rows *sql.Rows) error {
		var id int64
		var value sql.NullString
		if err := rows.Scan(&id, &value); err != nil {
			return err
		}
		out[id] = value.String
		return nil
	})
	return out, err
}

func queryIntNullTextPtrMap(ctx context.Context, c *sql.Conn, ids []int64, prefix, suffix string) (map[int64]*string, error) {
	out := make(map[int64]*string, len(ids))
	err := queryIntChunks(ctx, c, ids, prefix, suffix, func(rows *sql.Rows) error {
		var id int64
		var value sql.NullString
		if err := rows.Scan(&id, &value); err != nil {
			return err
		}
		if value.Valid {
			v := value.String
			out[id] = &v
		} else {
			out[id] = nil
		}
		return nil
	})
	return out, err
}

func wakeupChannelByIDOnConn(ctx context.Context, c *sql.Conn, channelID int64) (map[int64]wakeupChannelInfo, error) {
	channels := map[int64]wakeupChannelInfo{}
	var id int64
	var ctype sql.NullString
	var accID, spaceID sql.NullInt64
	err := c.QueryRowContext(ctx, "SELECT id, type, compte_id, espace_id FROM canal WHERE id=?", channelID).
		Scan(&id, &ctype, &accID, &spaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return channels, nil
	}
	if err != nil {
		return nil, err
	}
	channels[id] = wakeupChannelInfoOf(ctype, accID, spaceID)
	return channels, nil
}

func activePersonGroupsOnConn(ctx context.Context, c *sql.Conn, personIDs []int64) (map[int64][]int64, error) {
	groups := make(map[int64][]int64, len(personIDs))
	err := queryIntChunks(ctx, c, personIDs,
		"SELECT DISTINCT personne_id, groupe_id FROM groupe_membre WHERE valide_au IS NULL AND personne_id IN (",
		") ORDER BY personne_id, groupe_id",
		func(rows *sql.Rows) error {
			var personID, groupID int64
			if err := rows.Scan(&personID, &groupID); err != nil {
				return err
			}
			groups[personID] = append(groups[personID], groupID)
			return nil
		})
	return groups, err
}

func qualifyRuleTargets(ctx context.Context, c *sql.Conn, m QualifyMessage) (core.RuleTargetSet, error) {
	row, channels, err := qualifySituation(ctx, c, m.ID)
	if err != nil {
		return core.RuleTargetSet{}, err
	}
	var authorIDs []int64
	if authorID := intPtr(row, "auteur_personne_id"); authorID != nil {
		authorIDs = []int64{*authorID}
	}
	groupsByPerson, err := activePersonGroupsOnConn(ctx, c, authorIDs)
	if err != nil {
		return core.RuleTargetSet{}, err
	}
	return wakeupRuleContext(row, channels, groupsByPerson), nil
}

func qualifySituation(ctx context.Context, c *sql.Conn, id int64) (map[string]any, map[int64]wakeupChannelInfo, error) {
	row, err := oneRow(ctx, c, readableMessageByIDSQL(), id)
	if err != nil || row == nil {
		return nil, nil, err
	}
	channelID := intPtr(row, "canal_id")
	if channelID == nil {
		return row, map[int64]wakeupChannelInfo{}, nil
	}
	channels, err := wakeupChannelByIDOnConn(ctx, c, *channelID)
	if err != nil {
		return nil, nil, err
	}
	return row, channels, nil
}

func (d *DB) qualifyWhatIsLeft(ctx context.Context, in QualifyBlocksInput) (string, error) {
	var line string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, rerr := oneRow(ctx, c, readableMessageByIDSQL(), in.Message.ID)
		if rerr != nil || row == nil {
			return rerr
		}
		line, rerr = whatIsLeftOnConn(ctx, c, []map[string]any{row}, in.Tr)
		return rerr
	})
	return line, err
}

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
