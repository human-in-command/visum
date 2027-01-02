//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const triageReplyUnindexed = "(+r.emetteur IN ('titulaire','assistant','assistant_presume') OR (+r.emetteur IS NULL AND r.de_titulaire=1))"

// Reuse the known people (visum#24) only within one read, under the same key.
type knownPeople struct {
	ids     map[int64]bool
	checked map[int64]bool
	all     bool
}

func (p *knownPeople) read(ctx context.Context, c *sql.Conn) (map[int64]bool, error) {
	if !p.all {
		ids, err := searchIDSet(ctx, c, triageKnownSQL)
		if err != nil {
			return nil, err
		}
		p.ids = ids
		p.all = true
	}
	return p.ids, nil
}

func (p *knownPeople) readFor(ctx context.Context, c *sql.Conn, candidates []int64) (map[int64]bool, error) {
	if p.all {
		return p.ids, nil
	}
	if p.ids == nil {
		p.ids = map[int64]bool{}
	}
	missing := uniqueUncheckedIDs(candidates, p.checked)
	if len(missing) == 0 {
		return p.ids, nil
	}
	found, err := knownPeopleForIDs(ctx, c, missing)
	if err != nil {
		return nil, err
	}
	if p.checked == nil {
		p.checked = map[int64]bool{}
	}
	for _, id := range missing {
		p.checked[id] = true
	}
	for id := range found {
		p.ids[id] = true
	}
	return p.ids, nil
}

func uniqueUncheckedIDs(ids []int64, checked map[int64]bool) []int64 {
	out := make([]int64, 0, len(ids))
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if !checked[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func knownPeopleForIDs(ctx context.Context, c *sql.Conn, candidates []int64) (map[int64]bool, error) {
	known := map[int64]bool{}
	if err := collectAddressedKnown(ctx, c, candidates, known); err != nil {
		return nil, err
	}
	remaining := make([]int64, 0, len(candidates))
	for _, id := range candidates {
		if !known[id] {
			remaining = append(remaining, id)
		}
	}
	if len(remaining) == 0 {
		return known, nil
	}
	if err := collectRepliedKnown(ctx, c, remaining, known); err != nil {
		return nil, err
	}
	return known, nil
}

func valueRows(n int) string {
	if n <= 0 {
		return ""
	}
	return "(?)" + strings.Repeat(",(?)", n-1)
}

func collectAddressedKnown(ctx context.Context, c *sql.Conn, candidates []int64, known map[int64]bool) error {
	for _, chunk := range core.ChunkSlice(candidates, 200) {
		if err := collectKnownChunk(ctx, c,
			"WITH cands(id) AS (VALUES "+valueRows(len(chunk))+") "+
				"SELECT cands.id FROM cands WHERE EXISTS ("+
				"SELECT 1 FROM message_destinataire md CROSS JOIN message r ON r.id=md.message_id "+
				"WHERE md.personne_id=cands.id AND md."+addressedRoles+" AND "+triageReplyUnindexed+")",
			chunk, known); err != nil {
			return err
		}
	}
	return nil
}

func collectRepliedKnown(ctx context.Context, c *sql.Conn, candidates []int64, known map[int64]bool) error {
	for _, chunk := range core.ChunkSlice(candidates, 200) {
		if err := collectKnownChunk(ctx, c,
			"WITH cands(id) AS (VALUES "+valueRows(len(chunk))+") "+
				"SELECT cands.id FROM cands WHERE EXISTS ("+
				"SELECT 1 FROM (SELECT DISTINCT a.canal_id FROM message a WHERE a.auteur_personne_id=cands.id) ac "+
				"CROSS JOIN canal c ON c.id=ac.canal_id WHERE EXISTS ("+
				"SELECT 1 FROM (SELECT r.recu_le AS max_r FROM message r WHERE r.canal_id=ac.canal_id AND "+
				triageReplyUnindexed+" ORDER BY r.recu_le DESC LIMIT 1) rep "+
				"WHERE c.type='"+core.ChannelTypeChat1a1+"' OR EXISTS ("+
				"SELECT 1 FROM message a2 WHERE a2.auteur_personne_id=cands.id AND a2.canal_id=ac.canal_id "+
				"AND +a2.recu_le < rep.max_r)))",
			chunk, known); err != nil {
			return err
		}
	}
	return nil
}

func collectKnownChunk(ctx context.Context, c *sql.Conn, query string, chunk []int64,
	known map[int64]bool) (err error) {
	rows, err := c.QueryContext(ctx, query, intArgs(chunk)...)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		var id int64
		if scanErr := rows.Scan(&id); scanErr != nil {
			return scanErr
		}
		known[id] = true
	}
	return rows.Err()
}

func triageLastWrittenForChannels(ctx context.Context, c *sql.Conn, channelIDs []int64) (map[int64]string, error) {
	lastWritten := map[int64]string{}
	if len(channelIDs) == 0 {
		return lastWritten, nil
	}
	for _, chunk := range core.ChunkSlice(channelIDs, 500) {
		if err := collectLastWrittenChunk(ctx, c, chunk, lastWritten); err != nil {
			return nil, err
		}
	}
	return lastWritten, nil
}

func collectLastWrittenChunk(ctx context.Context, c *sql.Conn, chunk []int64, lastWritten map[int64]string) (err error) {
	rows, err := c.QueryContext(ctx,
		"SELECT c.id, (SELECT r.recu_le FROM message r WHERE r.canal_id=c.id AND "+triageReplyUnindexed+
			" ORDER BY r.recu_le DESC LIMIT 1) FROM canal c WHERE c.id IN ("+placeHolders(len(chunk))+")",
		intArgs(chunk)...)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		var id int64
		var le sql.NullString
		if scanErr := rows.Scan(&id, &le); scanErr != nil {
			return scanErr
		}
		if le.Valid {
			lastWritten[id] = le.String
		}
	}
	return rows.Err()
}

func scanTextPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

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

func triageCommon(ctx context.Context, c *sql.Conn, keyID int64, people *knownPeople) (triageCommonContext, error) {
	known, err := people.read(ctx, c)
	if err != nil {
		return triageCommonContext{}, err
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
	return triageCommonWith(ctx, c, keyID, known, lastWritten)
}

func triageCommonForRows(ctx context.Context, c *sql.Conn, keyID int64, people *knownPeople,
	rows []map[string]any) (triageCommonContext, error) {
	authorIDs, channelIDs := rowDistinctAuthorAndChannelIDs(rows)
	known, err := people.readFor(ctx, c, authorIDs)
	if err != nil {
		return triageCommonContext{}, err
	}
	lastWritten, err := triageLastWrittenForChannels(ctx, c, channelIDs)
	if err != nil {
		return triageCommonContext{}, err
	}
	return triageCommonWith(ctx, c, keyID, known, lastWritten)
}

func rowDistinctAuthorAndChannelIDs(rows []map[string]any) ([]int64, []int64) {
	authors := make([]int64, 0, len(rows))
	channels := make([]int64, 0, len(rows))
	seenAuthors := map[int64]bool{}
	seenChannels := map[int64]bool{}
	for _, row := range rows {
		if id, ok := mapInt(row, "auteur_personne_id"); ok && !seenAuthors[id] {
			seenAuthors[id] = true
			authors = append(authors, id)
		}
		if id, ok := mapInt(row, "canal_id"); ok && !seenChannels[id] {
			seenChannels[id] = true
			channels = append(channels, id)
		}
	}
	return authors, channels
}

func triageCommonWith(ctx context.Context, c *sql.Conn, keyID int64, known map[int64]bool,
	lastWritten map[int64]string) (triageCommonContext, error) {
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
