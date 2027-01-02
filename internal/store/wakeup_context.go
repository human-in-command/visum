//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type SeenOpenLine struct {
	ChannelID int64
	Title     *string
	Messages  int64
}

type MergeHint struct {
	ID          int64
	Slug        string
	Name        string
	Reason      string
	MergeCmd    string
	DistinctCmd string
}

type WakeupContext struct {
	Groups     []string
	SeenOpen   []SeenOpenLine
	MergeHints map[int64][]MergeHint
}

func (d *DB) WakeupContext(ctx context.Context, wakeupID int64, messages []WakeupMessageRow,
	tr *core.Translator) (WakeupContext, error) {
	out := WakeupContext{Groups: []string{}, SeenOpen: []SeenOpenLine{}, MergeHints: map[int64][]MergeHint{}}
	if len(messages) == 0 {
		return out, nil
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		channels, own := []int64{}, map[int64]bool{}
		seen := map[int64]bool{}
		for _, m := range messages {
			own[m.ID] = true
			if !seen[m.ChannelID] {
				seen[m.ChannelID] = true
				channels = append(channels, m.ChannelID)
			}
		}
		var err error
		if out.Groups, err = newGroupLinesOnConn(ctx, c, wakeupID, channels, d.nowISO(), tr); err != nil {
			return err
		}
		if out.SeenOpen, err = seenOpenOnConn(ctx, c, wakeupID, channels, own); err != nil {
			return err
		}
		out.MergeHints, err = d.mergeHintsOnConn(ctx, c, tr)
		return err
	})
	if err != nil {
		return WakeupContext{}, fmt.Errorf("read the context of wake-up %d: %w", wakeupID, err)
	}
	return out, nil
}

func earlierGroupChannelsSQL(n int) string {
	return "SELECT DISTINCT m.canal_id FROM reveil r " +
		"CROSS JOIN reveil_message rm ON rm.reveil_id=r.id " +
		"CROSS JOIN message m ON m.id=rm.message_id " +
		"WHERE r.id<? AND " + samePathAs("r") +
		" AND +rm.message_id IN (SELECT id FROM message WHERE canal_id IN (" + placeHolders(n) + "))"
}

func groupChannelIDsOnConn(ctx context.Context, c *sql.Conn, channels []int64) ([]int64, error) {
	if len(channels) == 0 {
		return nil, nil
	}
	found := map[int64]bool{}
	for _, chunk := range core.ChunkSlice(uniqueInt64s(channels), 500) {
		q := "SELECT c.id FROM canal c WHERE c.type IN ('chat_groupe','canal_equipe') AND c.id IN (" +
			placeHolders(len(chunk)) + ")"
		if err := scanInt64SetOnConn(ctx, c, found, q, int64Args(chunk)...); err != nil {
			return nil, err
		}
	}
	ids := make([]int64, 0, len(found))
	for id := range found {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}

func earlierGroupChannelsOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, groupIDs []int64) (map[int64]bool, error) {
	done := map[int64]bool{}
	for _, chunk := range core.ChunkSlice(groupIDs, 500) {
		args := append([]any{wakeupID, wakeupID}, int64Args(chunk)...)
		if err := scanInt64SetOnConn(ctx, c, done, earlierGroupChannelsSQL(len(chunk)), args...); err != nil {
			return nil, err
		}
	}
	return done, nil
}

func newGroupLinesOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, channels []int64,
	nowISO string, tr *core.Translator) ([]string, error) {
	groupIDs, err := groupChannelIDsOnConn(ctx, c, channels)
	if err != nil || len(groupIDs) == 0 {
		return []string{}, err
	}
	done, err := earlierGroupChannelsOnConn(ctx, c, wakeupID, groupIDs)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(groupIDs))
	for _, id := range groupIDs {
		if !done[id] {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return []string{}, nil
	}
	rows, err := rowMap(ctx, c, `SELECT c.id AS canal_id, c.titre, c.type AS canal_type, c.ref_externe, c.compte_id,
    (SELECT s.sujet_id FROM message s WHERE s.canal_id=c.id AND (s.sujet_id IS NOT NULL OR s.dossier_id IS NOT NULL)
     ORDER BY s.recu_le DESC, s.id DESC LIMIT 1) AS sujet_id
    FROM canal c WHERE c.type IN ('chat_groupe','canal_equipe') AND c.id IN (`+placeHolders(len(ids))+") ORDER BY c.id", int64Args(ids)...)
	if err != nil || len(rows) == 0 {
		return []string{}, err
	}
	rules, _, err := triageFollowRules(ctx, c)
	if err != nil {
		return nil, err
	}
	reader, err := newFollowFacts(ctx, c)
	if err != nil {
		return nil, err
	}
	lines := []string{}
	for _, row := range rows {
		id := mustInt(row, "canal_id")
		features := core.FollowMessageFeatures{ChannelID: &id, ChannelType: rowString(row, "canal_type"),
			ExternalRef: rowString(row, "ref_externe"), TopicID: intPtr(row, "sujet_id"), AccountID: intPtr(row, "compte_id")}
		place, err := reader.place(ctx, c, features, nowISO)
		if err != nil {
			return nil, err
		}
		if core.FollowGroupDecided(rules, features.WithStoredFacts(place)) {
			continue
		}
		command := fmt.Sprintf("`%s follow set --conversation %d --level %s --approval \"…\"`",
			tr.Prog, id, strings.Join(core.FollowLevels, "|"))
		lines = append(lines, tr.T("msg.services_suivi.undecided_group",
			core.StringParam("group", groupTitle(textPtr(row, "titre"))), core.StringParam("command", command)))
	}
	return lines, nil
}

func seenOpenOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, channels []int64,
	own map[int64]bool) ([]SeenOpenLine, error) {
	ordered := append([]int64{}, channels...)
	slices.Sort(ordered)
	othersByChan := make(map[int64][]int64, len(ordered))
	allOthers := []int64{}
	seenOther := map[int64]bool{}
	for _, channelID := range ordered {
		burst, err := channelBurstOnConn(ctx, c, channelID)
		if err != nil {
			return nil, err
		}
		others := []int64{}
		for _, id := range burst {
			if own[id] {
				continue
			}
			others = append(others, id)
			if !seenOther[id] {
				seenOther[id] = true
				allOthers = append(allOthers, id)
			}
		}
		if len(others) > 0 {
			othersByChan[channelID] = others
		}
	}
	if len(allOthers) == 0 {
		return []SeenOpenLine{}, nil
	}
	seenIDs, err := seenBeforeIDsOnConn(ctx, c, wakeupID, allOthers)
	if err != nil {
		return nil, err
	}
	out := []SeenOpenLine{}
	matchedChans := []int64{}
	for _, channelID := range ordered {
		others := othersByChan[channelID]
		if len(others) == 0 {
			continue
		}
		var n int64
		counted := map[int64]bool{}
		for _, id := range others {
			if seenIDs[id] && !counted[id] {
				counted[id] = true
				n++
			}
		}
		if n == 0 {
			continue
		}
		out = append(out, SeenOpenLine{ChannelID: channelID, Messages: n})
		matchedChans = append(matchedChans, channelID)
	}
	if len(matchedChans) == 0 {
		return out, nil
	}
	titles, err := channelTitlesByIDOnConn(ctx, c, matchedChans)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Title = titles[out[i].ChannelID]
	}
	return out, nil
}

func channelTitlesByIDOnConn(ctx context.Context, c *sql.Conn, channelIDs []int64) (map[int64]*string, error) {
	titles := make(map[int64]*string, len(channelIDs))
	for _, chunk := range core.ChunkSlice(channelIDs, 500) {
		rows, err := c.QueryContext(ctx,
			"SELECT id, titre FROM canal WHERE id IN ("+placeHolders(len(chunk))+")", int64Args(chunk)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var title sql.NullString
			if err := rows.Scan(&id, &title); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if title.Valid {
				v := title.String
				titles[id] = &v
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return titles, nil
}

func channelBurstOnConn(ctx context.Context, c *sql.Conn, channelID int64) ([]int64, error) {
	rows, err := rowMap(ctx, c, "SELECT id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id FROM message "+
		"WHERE canal_id=? AND "+unsealedMessageCondition("message")+" ORDER BY recu_le DESC, id DESC LIMIT 200", channelID)
	if err != nil {
		return nil, err
	}
	messages := make([]core.TriageMessage, 0, len(rows))
	for _, row := range rows {
		msg := core.TriageMessage{ID: mustInt(row, "id"), Status: rowString(row, "statut"),
			ReceivedAt: rowString(row, "recu_le"), FromOwner: mustInt(row, "de_titulaire") != 0,
			AuthorPersonID: intPtr(row, "auteur_personne_id")}
		if sender := textPtr(row, "emetteur"); sender != nil {
			msg.Sender, msg.HasSender = *sender, true
		}
		messages = append(messages, msg)
	}
	return core.BurstMessageIDs(messages, core.ActiveMessageStatuses, nil)
}

func seenBeforeIDsSQL(n int) string {
	return "SELECT DISTINCT rm.message_id FROM reveil r CROSS JOIN reveil_message rm ON rm.reveil_id=r.id " +
		"WHERE r.pris_en_compte_le IS NOT NULL AND r.id<? AND " + samePathAs("r") +
		" AND +rm.message_id IN (" + placeHolders(n) + ")"
}

func seenBeforeIDsOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, ids []int64) (map[int64]bool, error) {
	seen := map[int64]bool{}
	for _, chunk := range core.ChunkSlice(ids, 500) {
		args := append([]any{wakeupID, wakeupID}, int64Args(chunk)...)
		if err := scanInt64SetOnConn(ctx, c, seen, seenBeforeIDsSQL(len(chunk)), args...); err != nil {
			return nil, fmt.Errorf("count the messages already seen: %w", err)
		}
	}
	return seen, nil
}

var mergeSuggestionKeys = map[string]string{
	"nom_identique": "msg.fusion.suggest_name", "alias_partage": "msg.fusion.suggest_alias",
	"identite_partagee": "msg.fusion.suggest_identity", "membre_commun": "msg.fusion.suggest_member",
}

func (d *DB) mergeHintsOnConn(ctx context.Context, c *sql.Conn, tr *core.Translator) (map[int64][]MergeHint, error) {
	active, trust, err := d.duplicatesPeople(ctx, c)
	if err != nil {
		return nil, err
	}
	aliases, err := d.duplicatesAliases(ctx, c)
	if err != nil {
		return nil, err
	}
	identities, err := d.duplicatesIdentities(ctx, c)
	if err != nil {
		return nil, err
	}
	members, err := duplicatesMembers(ctx, c)
	if err != nil {
		return nil, err
	}
	dismissed, fusions, err := duplicatesDismissed(ctx, c)
	if err != nil {
		return nil, err
	}
	byID := map[int64]core.FusionPerson{}
	for _, person := range active {
		byID[person.ID] = person
	}
	hints := map[int64][]MergeHint{}
	for _, candidate := range core.FusionCandidates(active, aliases, identities,
		core.FusionFinalPairs(dismissed, fusions), core.FusionCommonMembers(members, identities)) {
		codes := core.FusionSuggestionReasons(candidate)
		if len(codes) == 0 {
			continue
		}
		reasons := make([]string, len(codes))
		for i, code := range codes {
			reasons[i] = tr.T(mergeSuggestionKeys[code])
		}
		reason := strings.Join(reasons, tr.ListSeparator())
		a, b := byID[candidate.A.ID], byID[candidate.B.ID]
		keep, absorbed := core.FusionOrder(core.FusionOrderPerson{ID: a.ID, Trust: trust[a.ID]},
			core.FusionOrderPerson{ID: b.ID, Trust: trust[b.ID]})
		merge := tr.T("msg.fusion.merge_command", core.IntParam("garde", keep.ID), core.IntParam("absorbe", absorbed.ID))
		distinct := tr.T("msg.fusion.distinct_command", core.IntParam("a", a.ID), core.IntParam("b", b.ID))
		for _, pair := range [][2]core.FusionPerson{{a, b}, {b, a}} {
			hints[pair[0].ID] = append(hints[pair[0].ID], MergeHint{ID: pair[1].ID, Slug: pair[1].Slug,
				Name: pair[1].Name, Reason: reason, MergeCmd: merge, DistinctCmd: distinct})
		}
	}
	return hints, nil
}
