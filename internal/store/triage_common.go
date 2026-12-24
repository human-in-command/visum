// What every row of a triage list is read against: the follow rules, the common ones and those of the reading key.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// triageCommon is `_contexte_commun`: known people, active follow rules, last owner writings and
// the owner's addresses.
type triageCommonContext struct {
	known     map[int64]bool
	rules     []core.FollowRule
	rulesByID map[int64]core.FollowRule
	// keyRules are the rules of the client key that reads (visum#961): they come before the common ones.
	keyRules     []core.FollowRule
	lastWritten  map[int64]string
	ownerMail    []string
	ownerMailSet map[string]bool
	// defaultsSince is when the base was converted to follow rules (visum#960), "" when it never was.
	defaultsSince string
}

func triageCommon(ctx context.Context, c *sql.Conn, keyID int64) (triageCommonContext, error) {
	knownRows, err := rowMap(ctx, c, triageKnownSQL)
	if err != nil {
		return triageCommonContext{}, err
	}
	known := map[int64]bool{}
	for _, row := range knownRows {
		if id, ok := mapInt(row, "id"); ok {
			known[id] = true
		}
	}
	rules, rulesByID, err := triageFollowRules(ctx, c)
	if err != nil {
		return triageCommonContext{}, err
	}
	var keyRules []core.FollowRule
	if keyID != 0 {
		if keyRules, err = loadKeyFollowRules(ctx, c, keyID); err != nil {
			return triageCommonContext{}, err
		}
	}
	lastRows, err := rowMap(ctx, c, triageLastWrittenSQL)
	if err != nil {
		return triageCommonContext{}, err
	}
	lastWritten := map[int64]string{}
	for _, row := range lastRows {
		if id, ok := mapInt(row, "canal_id"); ok {
			lastWritten[id] = rowString(row, "le")
		}
	}
	addresses, err := ownerAddresses(ctx, c)
	if err != nil {
		return triageCommonContext{}, err
	}
	mails := make([]string, 0, len(addresses))
	for mail := range addresses {
		mails = append(mails, mail)
	}
	since, err := followDefaultsSince(ctx, c)
	if err != nil {
		return triageCommonContext{}, err
	}
	return triageCommonContext{
		known: known, rules: rules, rulesByID: rulesByID, keyRules: keyRules,
		lastWritten: lastWritten, ownerMail: mails, ownerMailSet: addresses, defaultsSince: since,
	}, nil
}

// triageFollowRules loads the active follow rules with their lineage, plus the implicit mute
// rules of the do-not-handle topics (`regles_actives`).
func triageFollowRules(ctx context.Context, c *sql.Conn) ([]core.FollowRule, map[int64]core.FollowRule, error) {
	rules, err := loadActiveFollowRules(ctx, c)
	if err != nil {
		return nil, nil, err
	}
	parents := map[int64]int64{}
	hasParent := false
	allRows, err := rowMap(ctx, c, "SELECT id, remplace_id FROM follow_rule")
	if err != nil {
		return nil, nil, err
	}
	for _, row := range allRows {
		if replaced, ok := mapInt(row, "remplace_id"); ok && replaced != 0 {
			parents[mustInt(row, "id")] = replaced
			hasParent = true
		}
	}
	byID := map[int64]core.FollowRule{}
	for i := range rules {
		id := *rules[i].ID
		if hasParent {
			rules[i].ReplacedIDs = core.FollowLineage(id, parents)
		}
		byID[id] = rules[i]
	}
	topicRows, err := rowMap(ctx, c, "SELECT id FROM sujet WHERE perimetre='ne_pas_traiter'")
	if err != nil {
		return nil, nil, err
	}
	topicIDs := make([]int64, 0, len(topicRows))
	for _, row := range topicRows {
		topicIDs = append(topicIDs, mustInt(row, "id"))
	}
	rules = append(rules, core.ImplicitFollowRules(topicIDs)...)
	return rules, byID, nil
}

// resolveForReader resolves the rules of the key that reads first, the common ones when none of its own applies:
// it answers the rules that decided, and whether they are the key's own.
func resolveForReader(common triageCommonContext, features core.FollowMessageFeatures, participates bool) (
	core.FollowResolution, core.FollowMessageFeatures, []core.FollowRule, bool) {
	if len(common.keyRules) > 0 {
		if res, read := core.ResolveFollowOfStored(common.keyRules, features, participates); res.Rule != nil {
			return res, read, common.keyRules, true
		}
	}
	res, read := core.ResolveFollowOfStored(common.rules, features, participates)
	return res, read, common.rules, false
}
