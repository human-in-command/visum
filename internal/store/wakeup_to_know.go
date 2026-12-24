// The first parts of the `to_know` block of `wakeup show` (ported from `a_savoir`, `_personnes`, `_regles`,
// `_oublis` and `espace_incertain` in `services_brief.py`): the people who wrote, the rules of the moment, the
// general rules applied, what may have been forgotten, and whether the space is uncertain. Strictly
// read-only; the state and the line of upkeep come with the next step, and nothing calls this yet. A part that
// cannot be read is left out with a warning, never a failure.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// wakeupMoment is the moment of the rules shown with a received message.
const wakeupMoment = "message_received"

// ToKnowSituation is what one block is about: the conversation of a wake-up, its last message, and the people
// who wrote in it, the author of the last message first.
type ToKnowSituation struct {
	People     []int64
	Channel    map[string]any
	Message    map[string]any
	Precedents []int64 // the other messages of the wake-up in this conversation
}

// ToKnowOptions are the choices of one reading.
type ToKnowOptions struct {
	NowISO   string
	Location *time.Location
	Compact  bool // the general rules as one line of ids (not `--full-rules`)
	// Moments are the moments of the rules shown, the first one the main one: the moment of a received message
	// when empty. WithoutProposal leaves one proposal out of the state (the one being written).
	Moments         []string
	WithoutProposal *int64
}

// ToKnowBase is the first parts of one block, with the trace of every rule shown and the warnings.
type ToKnowBase struct {
	People         []core.Value
	Rules          []BriefRuleLine
	GeneralRuleIDs []int64
	Forgotten      []string
	Cuts           []string
	Trace          []ruleTraceEntry
	SpaceUncertain bool
	Warnings       []string
}

// WakeupToKnowSituations groups the messages of a wake-up by conversation, in the order the first of each
// was received: the last message of the conversation, and the people who wrote, the latest author first.
func (d *DB) WakeupToKnowSituations(ctx context.Context, wakeupID int64) ([]ToKnowSituation, error) {
	var out []ToKnowSituation
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT m.* FROM reveil_message rm JOIN message m ON m.id=rm.message_id "+
			"WHERE rm.reveil_id=? AND "+unsealedMessageCondition("m")+" ORDER BY m.recu_le", wakeupID)
		if err != nil {
			return err
		}
		order, byChannel := []int64{}, map[int64][]map[string]any{}
		for _, row := range rows {
			id := mustInt(row, "canal_id")
			if _, seen := byChannel[id]; !seen {
				order = append(order, id)
			}
			byChannel[id] = append(byChannel[id], row)
		}
		for _, id := range order {
			sit, err := toKnowSituationOf(ctx, c, byChannel[id])
			if err != nil {
				return err
			}
			out = append(out, sit)
		}
		return nil
	})
	return out, err
}

func toKnowSituationOf(ctx context.Context, c *sql.Conn, messages []map[string]any) (ToKnowSituation, error) {
	last := messages[len(messages)-1]
	channels, err := rowMap(ctx, c, "SELECT * FROM canal WHERE id=?", mustInt(last, "canal_id"))
	if err != nil {
		return ToKnowSituation{}, err
	}
	sit := ToKnowSituation{Message: last}
	for _, earlier := range messages[:len(messages)-1] {
		sit.Precedents = append(sit.Precedents, mustInt(earlier, "id"))
	}
	if len(channels) > 0 {
		sit.Channel = channels[0]
	}
	authors, seen := []int64{}, map[int64]bool{}
	for i := len(messages) - 1; i >= 0; i-- {
		if id := mustInt(messages[i], "auteur_personne_id"); id != 0 && !seen[id] {
			seen[id] = true
			authors = append(authors, id)
		}
	}
	sit.People = core.PersonOrder(intPtr(last, "auteur_personne_id"), authors)
	return sit, nil
}

// ToKnowBase reads the first parts of the block of one situation. Each part that fails is left out and said in
// the warnings.
func (d *DB) ToKnowBase(ctx context.Context, sit ToKnowSituation, opts ToKnowOptions, tr *core.Translator) ToKnowBase {
	out := ToKnowBase{Rules: []BriefRuleLine{}, GeneralRuleIDs: []int64{}, Forgotten: []string{}, Cuts: []string{}}
	warn := func(part string, err error) {
		out.Warnings = append(out.Warnings, briefPartMissingWarning(tr, part, err))
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rules, gen, trace, cuts, rerr := toKnowRulesOnConn(ctx, c, sit, opts, tr)
		if rerr != nil {
			warn("regles", rerr)
			return nil
		}
		out.Rules, out.GeneralRuleIDs, out.Trace, out.Cuts = rules, gen, trace, cuts
		return nil
	})
	if err != nil {
		warn("regles", err)
	}
	people, cut, err := d.toKnowPeople(ctx, sit.People, tr)
	if err != nil {
		warn("personnes", err)
	} else if out.People = people; cut != "" {
		out.Cuts = append(out.Cuts, cut)
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		if out.Forgotten, rerr = d.toKnowForgottenOnConn(ctx, c, sit, tr); rerr != nil {
			warn("oublis", rerr)
			out.Forgotten = []string{}
		}
		if len(sit.People) > 0 {
			if out.SpaceUncertain, rerr = spaceUncertainOnConn(ctx, c, sit); rerr != nil {
				warn("etat", rerr)
			}
		}
		return nil
	})
	if err != nil {
		warn("oublis", err)
	}
	if out.SpaceUncertain {
		out.Cuts = append(out.Cuts, core.WhichSpaceCut(tr))
	}
	return out
}

// toKnowRulesOnConn is `_regles`: the rules of the moment for the situation, the general ones compacted into
// their ids when asked, the trace of every rule shown, and the cuts.
func toKnowRulesOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation, opts ToKnowOptions,
	tr *core.Translator) ([]BriefRuleLine, []int64, []ruleTraceEntry, []string, error) {
	loaded, err := loadRulesOnConn(ctx, c)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	target, err := toKnowRuleTargets(ctx, c, sit)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	moments := opts.Moments
	if len(moments) == 0 {
		moments = []string{wakeupMoment}
	}
	shown, left := core.RulesToShow(storedRulesOf(loaded), moments, target, opts.NowISO, core.ToKnowMaxGeneral)
	cuts := []string{}
	for _, moment := range moments {
		if n := left[moment]; n > 0 {
			cuts = append(cuts, core.MoreRulesCut(tr, n, moment))
		}
	}
	trace := make([]ruleTraceEntry, 0, len(shown))
	for _, pair := range shown {
		trace = append(trace, ruleTraceEntry{ruleID: pair.Rule.ID, moment: pair.Moment})
	}
	generalIDs := []int64{}
	if opts.Compact {
		shown, generalIDs = core.SplitGeneralRules(shown)
	}
	byID := loadedRulesByID(loaded)
	lines := make([]BriefRuleLine, 0, len(shown))
	for _, pair := range shown {
		line := BriefRuleLine{ID: pair.Rule.ID, Text: pair.Rule.Text, ToSort: pair.Rule.ToSort}
		if entry, ok := byID[pair.Rule.ID]; ok {
			line.EndsAt = localPtr(entry.rule.EndsAt, opts.Location)
		}
		lines = append(lines, line)
	}
	return lines, generalIDs, trace, cuts, nil
}

// toKnowRuleTargets is `contexte_regles`: the people and their groups, the conversation with its type, account
// and space, the topic, the case and the message of the situation.
func toKnowRuleTargets(ctx context.Context, c *sql.Conn, sit ToKnowSituation) (core.RuleTargetSet, error) {
	set := core.RuleTargetSet{Person: slices.Clone(sit.People)}
	if len(sit.People) > 0 {
		args := make([]any, len(sit.People))
		for i, id := range sit.People {
			args[i] = id
		}
		rows, err := rowMap(ctx, c, "SELECT DISTINCT groupe_id FROM groupe_membre WHERE valide_au IS NULL "+
			"AND personne_id IN ("+placeHolders(len(args))+")", args...)
		if err != nil {
			return set, err
		}
		for _, row := range rows {
			set.Group = append(set.Group, mustInt(row, "groupe_id"))
		}
	}
	if sit.Message != nil {
		if id := intPtr(sit.Message, "sujet_id"); id != nil {
			set.Topic = []int64{*id}
		}
		if id := intPtr(sit.Message, "dossier_id"); id != nil {
			set.Case = []int64{*id}
		}
		set.Message = []int64{mustInt(sit.Message, "id")}
	}
	if sit.Channel != nil {
		set.Discussion = []int64{mustInt(sit.Channel, "id")}
		if kind := rowString(sit.Channel, "type"); kind != "" {
			set.ConversationType = []string{kind}
		}
		if id := intPtr(sit.Channel, "compte_id"); id != nil {
			set.Account = []int64{*id}
		}
		if id := intPtr(sit.Channel, "espace_id"); id != nil {
			set.Space = []int64{*id}
		}
	}
	return set, nil
}

// spaceUncertainOnConn is `espace_incertain`: several spaces are active and nothing says which one this is.
func spaceUncertainOnConn(ctx context.Context, c *sql.Conn, sit ToKnowSituation) (bool, error) {
	if sit.Channel != nil && intPtr(sit.Channel, "espace_id") != nil {
		return false, nil
	}
	var n int64
	if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM espace WHERE actif=1").Scan(&n); err != nil {
		return false, err
	}
	return n > 1, nil
}
