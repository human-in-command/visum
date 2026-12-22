// The reads around a wake-up that `wakeup show` adds to its messages (ported from `reveil_voir` in
// `services_etat.py`): the groups still to decide that no earlier wake-up said (`lignes_groupes_lus`),
// the messages already seen of the same conversations (`_rafales`, `messages_vus`), and the "maybe the
// same person as" suggestions (`services_fusion.suggestions`). Strictly read-only.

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

// SeenOpenLine counts the messages of a conversation already seen in an acknowledged wake-up, still open.
type SeenOpenLine struct {
	ChannelID int64
	Title     *string
	Messages  int64
}

// MergeHint is a "maybe the same person as" suggestion with its two gestures.
type MergeHint struct {
	ID          int64
	Slug        string
	Name        string
	Reason      string
	MergeCmd    string
	DistinctCmd string
}

// WakeupContext is what surrounds the messages of a wake-up.
type WakeupContext struct {
	Groups     []string
	SeenOpen   []SeenOpenLine
	MergeHints map[int64][]MergeHint
}

// WakeupContext reads the groups to decide, the seen-again counts and the merge suggestions for the
// messages of a wake-up. Nothing is written.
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
		out.MergeHints, err = mergeHintsOnConn(ctx, c, tr)
		return err
	})
	if err != nil {
		return WakeupContext{}, fmt.Errorf("read the context of wake-up %d: %w", wakeupID, err)
	}
	return out, nil
}

// newGroupLinesOnConn is `lignes_groupes_lus` for the channels no earlier wake-up held: the line to say for
// each group still to decide, by channel id.
func newGroupLinesOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, channels []int64,
	nowISO string, tr *core.Translator) ([]string, error) {
	earlier, err := rowMap(ctx, c, "SELECT DISTINCT m.canal_id FROM reveil_message rm JOIN message m ON m.id=rm.message_id "+
		"JOIN reveil r ON r.id=rm.reveil_id WHERE rm.reveil_id<? AND "+samePathAs("r"), wakeupID, wakeupID)
	if err != nil {
		return nil, err
	}
	done := map[int64]bool{}
	for _, row := range earlier {
		done[mustInt(row, "canal_id")] = true
	}
	ids := []int64{}
	for _, id := range channels {
		if !done[id] {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return []string{}, nil
	}
	fresh := make([]any, len(ids))
	for i, id := range ids {
		fresh[i] = id
	}
	rows, err := rowMap(ctx, c, `SELECT c.id AS canal_id, c.titre, c.type AS canal_type, c.ref_externe, c.compte_id,
    (SELECT s.sujet_id FROM message s WHERE s.canal_id=c.id AND (s.sujet_id IS NOT NULL OR s.dossier_id IS NOT NULL)
     ORDER BY s.recu_le DESC, s.id DESC LIMIT 1) AS sujet_id
    FROM canal c WHERE c.type IN ('chat_groupe','canal_equipe') AND c.id IN (`+placeHolders(len(fresh))+") ORDER BY c.id", fresh...)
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

// seenOpenOnConn counts, per conversation, the messages of its burst that an earlier acknowledged wake-up
// already held (`_rafales` then `messages_vus`), the wake-up's own messages left out.
func seenOpenOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, channels []int64,
	own map[int64]bool) ([]SeenOpenLine, error) {
	ordered := append([]int64{}, channels...)
	slices.Sort(ordered)
	out := []SeenOpenLine{}
	for _, channelID := range ordered {
		burst, err := channelBurstOnConn(ctx, c, channelID)
		if err != nil {
			return nil, err
		}
		others := []int64{}
		for _, id := range burst {
			if !own[id] {
				others = append(others, id)
			}
		}
		n, err := seenBeforeOnConn(ctx, c, wakeupID, others)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			continue
		}
		line := SeenOpenLine{ChannelID: channelID, Messages: n}
		title, err := rowMap(ctx, c, "SELECT titre FROM canal WHERE id=?", channelID)
		if err != nil {
			return nil, err
		}
		if len(title) > 0 {
			line.Title = textPtr(title[0], "titre")
		}
		out = append(out, line)
	}
	return out, nil
}

// channelBurstOnConn is the burst of a conversation, from its last 200 visible messages (`_rafales`).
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

// seenBeforeOnConn counts those of the messages held by an acknowledged wake-up older than this one
// (`messages_vus` with `avant`).
func seenBeforeOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	args := []any{wakeupID, wakeupID, wakeupID}
	for _, id := range ids {
		args = append(args, id)
	}
	var n int64
	err := c.QueryRowContext(ctx, "SELECT COUNT(DISTINCT rm.message_id) FROM reveil_message rm "+
		"JOIN reveil r ON r.id=rm.reveil_id WHERE r.pris_en_compte_le IS NOT NULL AND (? IS NULL OR r.id<?) "+
		"AND "+samePathAs("r")+" "+
		"AND rm.message_id IN ("+placeHolders(len(ids))+")", args...).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count the messages already seen: %w", err)
	}
	return n, nil
}

// mergeSuggestionKeys maps the suggestion codes to their catalogue keys (`SUGGESTIONS`).
var mergeSuggestionKeys = map[string]string{
	"nom_identique": "msg.fusion.suggest_name", "alias_partage": "msg.fusion.suggest_alias",
	"identite_partagee": "msg.fusion.suggest_identity", "membre_commun": "msg.fusion.suggest_member",
}

// mergeHintsOnConn is `services_fusion.suggestions`: for each person, the people they may be the same as, with
// the command that unites the two records and the one that declares them distinct. A suggestion has no effect.
func mergeHintsOnConn(ctx context.Context, c *sql.Conn, tr *core.Translator) (map[int64][]MergeHint, error) {
	active, trust, err := duplicatesPeople(ctx, c)
	if err != nil {
		return nil, err
	}
	aliases, err := duplicatesAliases(ctx, c)
	if err != nil {
		return nil, err
	}
	identities, err := duplicatesIdentities(ctx, c)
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
