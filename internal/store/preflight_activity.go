//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const activityCandidateLimit = 200

func (d *DB) OwnerPersonIDs(ctx context.Context) ([]int64, error) {
	var ids []int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1")
		for _, row := range rows {
			if id, ok := mapInt(row, "id"); ok {
				ids = append(ids, id)
			}
		}
		return err
	})
	return ids, err
}

func RecipientPersonIDs(stored string, owners []int64) []int64 {
	var recipients []struct {
		PersonID *json.Number `json:"personne_id"`
	}
	if json.Unmarshal([]byte(stored), &recipients) != nil {
		return nil
	}
	seen := map[int64]bool{}
	for _, id := range owners {
		seen[id] = true
	}
	var ids []int64
	for _, r := range recipients {
		if r.PersonID == nil {
			continue
		}
		if id, err := r.PersonID.Int64(); err == nil && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

type ActivityTargets struct {
	PersonIDs []int64
	TopicIDs  []int64
	Excluded  []int64
}

func (d *DB) PreflightActivityTargets(ctx context.Context, facts PreflightFacts) (ActivityTargets, error) {
	owners, err := d.OwnerPersonIDs(ctx)
	if err != nil {
		return ActivityTargets{}, err
	}
	targets := ActivityTargets{PersonIDs: RecipientPersonIDs(facts.Recipients, owners)}
	if facts.TopicID != nil {
		targets.TopicIDs = append(targets.TopicIDs, *facts.TopicID)
	}
	if facts.MessageID != nil {
		targets.Excluded = []int64{*facts.MessageID}
		err = d.readConn(ctx, func(c *sql.Conn) error {
			row, err := oneRow(ctx, c, "SELECT sujet_id FROM message WHERE id=?", *facts.MessageID)
			if err != nil || row == nil {
				return err
			}
			if topic := intPtr(row, "sujet_id"); topic != nil && !slices.Contains(targets.TopicIDs, *topic) {
				targets.TopicIDs = append(targets.TopicIDs, *topic)
			}
			return nil
		})
	}
	return targets, err
}

type ActivityQuery struct {
	PersonIDs []int64
	TopicIDs  []int64
	ChannelID int64
	Since     string
	MaxOpenID *int64 // the highest message id when it was opened, when it noted one
}

func intArgs(ids []int64) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return args
}

type activityWindow struct {
	bound       string
	maxOpenID   *int64
	withCreated bool
}

func activityChatChannelsCTE(pids []int64, channelID int64) (string, []any) {
	marks := placeHolders(len(pids))
	cte := "chat_channels(id) AS MATERIALIZED (" +
		"SELECT c.id FROM canal c CROSS JOIN canal_membre cm ON cm.canal_id=c.id " +
		"WHERE c.type='chat_1a1' AND c.id<>? AND cm.personne_id IN (" + marks + ") AND cm.parti_le IS NULL " +
		"UNION SELECT m.canal_id FROM message m CROSS JOIN canal c ON c.id=m.canal_id " +
		"WHERE m.auteur_personne_id IN (" + marks + ") AND c.type='chat_1a1' AND c.id<>?)"
	params := make([]any, 0, 2*len(pids)+2)
	params = append(params, channelID)
	params = append(params, intArgs(pids)...)
	params = append(params, intArgs(pids)...)
	params = append(params, channelID)
	return cte, params
}

func activityPersonBranches(pids []int64, channelID int64, w activityWindow) ([]string, []any) {
	marks := placeHolders(len(pids))
	branches := []string{
		"SELECT m.id FROM message m WHERE m.auteur_personne_id IN (" + marks + ") AND m.canal_id<>?",
		"SELECT m.id FROM message_destinataire md CROSS JOIN message m ON m.id=md.message_id " +
			"WHERE md." + addressedRoles + " AND md.personne_id IN (" + marks + ") AND m.canal_id<>?",
	}
	params := make([]any, 0, 2*len(pids)+4)
	params = append(params, intArgs(pids)...)
	params = append(params, channelID)
	params = append(params, intArgs(pids)...)
	params = append(params, channelID)
	switch {
	case w.maxOpenID != nil:
		branches = append(branches,
			"SELECT m.id FROM chat_channels cc CROSS JOIN message m ON m.canal_id=cc.id WHERE m.recu_le>=?",
			"SELECT m.id FROM message m WHERE m.id>? AND m.canal_id IN (SELECT id FROM chat_channels)")
		params = append(params, w.bound, *w.maxOpenID)
	case !w.withCreated && w.bound != "":
		branches = append(branches,
			"SELECT m.id FROM chat_channels cc CROSS JOIN message m ON m.canal_id=cc.id WHERE m.recu_le>=?")
		params = append(params, w.bound)
	default:
		branches = append(branches,
			"SELECT m.id FROM chat_channels cc CROSS JOIN message m ON m.canal_id=cc.id")
	}
	return branches, params
}

func activityCandidatesSQL(pids, topicIDs []int64, channelID int64, w activityWindow) (string, []any) {
	var ctes, branches []string
	var params []any
	if len(pids) > 0 {
		chatCTE, chatParams := activityChatChannelsCTE(pids, channelID)
		ctes = append(ctes, chatCTE)
		params = append(params, chatParams...)
		personBranches, personParams := activityPersonBranches(pids, channelID, w)
		branches = append(branches, personBranches...)
		params = append(params, personParams...)
	}
	if len(topicIDs) > 0 {
		branches = append(branches, "SELECT m.id FROM message m WHERE m.sujet_id IS NOT NULL AND m.sujet_id IN ("+
			placeHolders(len(topicIDs))+")")
		params = append(params, intArgs(topicIDs)...)
	}
	ctes = append(ctes, "cand(id) AS MATERIALIZED ("+strings.Join(branches, " UNION ")+")")
	conds := []string{"c.type NOT IN ('notes','agenda')"}
	switch {
	case w.maxOpenID != nil:
		conds = append(conds, "(m.recu_le>=? OR m.id>?)")
		params = append(params, w.bound, *w.maxOpenID)
	case w.withCreated:
		conds = append(conds, "(m.recu_le>=? OR m.cree_le>=?)")
		params = append(params, w.bound, w.bound)
	case w.bound != "":
		conds = append(conds, "m.recu_le>=?")
		params = append(params, w.bound)
	}
	params = append(params, activityCandidateLimit)
	query := "WITH " + strings.Join(ctes, ", ") + " " +
		"SELECT m.id, m.canal_id, c.type AS canal_type, c.titre AS canal_titre, " +
		"c.ref_externe AS canal_ref, m.ref_message, m.recu_le, m.cree_le, m.auteur_personne_id, " +
		"COALESCE(m.auteur_nom, pe.nom) AS auteur_nom, m.auteur_mail, m.de_titulaire, m.emetteur, m.sujet_id, " +
		"m.objet, m.corps_texte FROM cand CROSS JOIN message m ON m.id=cand.id JOIN canal c ON c.id=m.canal_id " +
		"LEFT JOIN personne pe ON pe.id=m.auteur_personne_id WHERE " + strings.Join(conds, " AND ") + " AND " +
		unsealedMessageCondition("m") + " ORDER BY m.recu_le DESC, m.id DESC LIMIT ?"
	return query, params
}

func activityQuerySQL(q ActivityQuery) (string, []any, error) {
	opened, err := core.ParseUTC(q.Since)
	if err != nil {
		return "", nil, fmt.Errorf("read the activity since %q: %w", q.Since, err)
	}
	bound := core.ToUTCISO(opened.Add(-24 * time.Hour))[:19]
	query, params := activityCandidatesSQL(q.PersonIDs, q.TopicIDs, q.ChannelID, activityWindow{
		bound:       bound,
		maxOpenID:   q.MaxOpenID,
		withCreated: q.MaxOpenID == nil,
	})
	return query, params, nil
}

func openActivityQuerySQL(pids, topicIDs []int64, channelID int64, since string) (string, []any, error) {
	var bound string
	if since != "" {
		parsed, err := core.ParseUTC(since)
		if err != nil {
			return "", nil, err
		}
		bound = core.ToUTCISO(parsed.Add(-24 * time.Hour))[:19]
	}
	query, params := activityCandidatesSQL(pids, topicIDs, channelID, activityWindow{bound: bound})
	return query, params, nil
}

func (d *DB) readActivityCandidates(ctx context.Context, query string, params []any, tr *core.Translator) ([]core.ActivityCandidate, error) {
	var out []core.ActivityCandidate
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, query, params...)
		if err != nil {
			return err
		}
		out, err = hydrateActivity(ctx, c, rows, tr)
		return err
	})
	return out, err
}

func (d *DB) activityCandidates(ctx context.Context, q ActivityQuery, tr *core.Translator) ([]core.ActivityCandidate, error) {
	if len(q.PersonIDs) == 0 && len(q.TopicIDs) == 0 {
		return nil, nil
	}
	query, params, err := activityQuerySQL(q)
	if err != nil {
		return nil, err
	}
	return d.readActivityCandidates(ctx, query, params, tr)
}

func hydrateActivity(ctx context.Context, c *sql.Conn, rows []map[string]any, tr *core.Translator) ([]core.ActivityCandidate, error) {
	var candidates []core.ActivityCandidate
	var ids, chats []string
	chatSeen := map[int64]bool{}
	for _, row := range rows {
		id, okID := mapInt(row, "id")
		channelID, okChannel := mapInt(row, "canal_id")
		if !okID || !okChannel || rowString(row, "recu_le") == "" {
			continue
		}
		sender, owner := textPtr(row, "emetteur"), false
		if flag, ok := mapInt(row, "de_titulaire"); ok {
			owner = flag != 0
		}
		name, mail := textPtr(row, "auteur_nom"), textPtr(row, "auteur_mail")
		candidates = append(candidates, core.ActivityCandidate{ID: id, ChannelID: &channelID,
			ChannelType: rowString(row, "canal_type"), ReceivedAt: rowString(row, "recu_le"),
			CreatedAt: textPtr(row, "cree_le"), RefMessage: textPtr(row, "ref_message"), TopicID: intPtr(row, "sujet_id"),
			AuthorPersonID: intPtr(row, "auteur_personne_id"), ChannelTitle: textPtr(row, "canal_titre"),
			ChannelRef: textPtr(row, "canal_ref"), AuthorLabel: authorDisplay(sender, owner, name, mail, tr),
			Subject: rowString(row, "objet"), Body: rowString(row, "corps_texte")})
		ids = append(ids, fmt.Sprint(id))
		if rowString(row, "canal_type") == "chat_1a1" && !chatSeen[channelID] {
			chatSeen[channelID] = true
			chats = append(chats, fmt.Sprint(channelID))
		}
	}
	recipients := map[int64][]int64{}
	if err := chunked(ids, func(chunk []string) error {
		found, err := rowMap(ctx, c, "SELECT message_id, personne_id FROM message_destinataire WHERE personne_id IS NOT NULL AND "+addressedRoles+" "+
			"AND message_id IN ("+placeHolders(len(chunk))+")", stringArgs(chunk)...)
		for _, row := range found {
			message, _ := mapInt(row, "message_id")
			person, _ := mapInt(row, "personne_id")
			recipients[message] = appendUnique(recipients[message], person)
		}
		return err
	}); err != nil {
		return nil, err
	}
	members := map[int64][]int64{}
	if err := chunked(chats, func(chunk []string) error {
		marks := placeHolders(len(chunk))
		found, err := rowMap(ctx, c, "SELECT canal_id, personne_id FROM canal_membre WHERE parti_le IS NULL AND personne_id IS NOT NULL "+
			"AND canal_id IN ("+marks+") UNION SELECT canal_id, auteur_personne_id AS personne_id FROM message "+
			"WHERE auteur_personne_id IS NOT NULL AND canal_id IN ("+marks+")", append(stringArgs(chunk), stringArgs(chunk)...)...)
		for _, row := range found {
			channel, _ := mapInt(row, "canal_id")
			person, _ := mapInt(row, "personne_id")
			members[channel] = appendUnique(members[channel], person)
		}
		return err
	}); err != nil {
		return nil, err
	}
	for i := range candidates {
		candidates[i].RecipientPersonIDs = recipients[candidates[i].ID]
		if candidates[i].ChannelType == "chat_1a1" {
			candidates[i].OneToOneMemberIDs = members[*candidates[i].ChannelID]
		}
	}
	return candidates, nil
}

func appendUnique(ids []int64, id int64) []int64 {
	if slices.Contains(ids, id) {
		return ids
	}
	return append(ids, id)
}

type LocalActivityRequest struct {
	Channel    PreflightChannel
	Targets    ActivityTargets
	OpenedAt   string
	MaxOpenID  *int64
	Seen       []string
	Translator *core.Translator
}

func (d *DB) LocalActivity(ctx context.Context, req LocalActivityRequest) ([]core.ActivityCandidate, error) {
	if len(req.Targets.PersonIDs) == 0 && len(req.Targets.TopicIDs) == 0 {
		return nil, nil
	}
	candidates, err := d.activityCandidates(ctx, ActivityQuery{PersonIDs: req.Targets.PersonIDs, TopicIDs: req.Targets.TopicIDs,
		ChannelID: req.Channel.ID, Since: req.OpenedAt, MaxOpenID: req.MaxOpenID}, req.Translator)
	if err != nil {
		return nil, err
	}
	channel, since := req.Channel.ID, req.OpenedAt
	return core.SelectActivity(candidates, core.ActivitySelection{PersonIDs: req.Targets.PersonIDs, TopicIDs: req.Targets.TopicIDs,
		ChannelID: &channel, SinceISO: &since, ExcludeIDs: req.Targets.Excluded, Mode: core.ActivityModeAfterOpen,
		MaxOpenID: req.MaxOpenID, Seen: req.Seen}), nil
}

func (d *DB) CollectionPasses(ctx context.Context) ([]core.CollectionPass, error) {
	var passes []core.CollectionPass
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT p.connecteur, MAX(p.fin) AS fin FROM passe p LEFT JOIN compte cp ON cp.id = p.compte_id "+
			"WHERE p.mode <> 'a_sec' AND (p.compte_id IS NULL OR cp.actif = 1) GROUP BY p.connecteur ORDER BY p.connecteur")
		for _, row := range rows {
			if connector := rowString(row, "connecteur"); connector != "" {
				passes = append(passes, core.CollectionPass{Connector: connector, FinishedAt: textPtr(row, "fin")})
			}
		}
		return err
	})
	return passes, err
}

// ":teams" passes of a provider without chats are omitted, so no false staleness warning.
func (d *DB) collectionFreshness(ctx context.Context, now string, loc *time.Location, freshnessMin int,
	supportsChats func(provider string) bool, tr *core.Translator) (*core.FreshnessReport, error) {
	passes, err := d.CollectionPasses(ctx)
	if err != nil {
		return nil, err
	}
	passes = core.FilterRelevantCollectionPasses(passes, supportsChats)
	return core.EvaluateCollectionFreshness(passes, now, loc, freshnessMin, tr), nil
}

func (d *DB) readOpenActivity(ctx context.Context, in PreflightContextInput, out *PreflightContextBundle) error {
	owners, err := d.OwnerPersonIDs(ctx)
	if err != nil {
		return err
	}
	nonOwnerPIDs := make([]int64, 0, len(in.PersonIDs))
	for _, id := range in.PersonIDs {
		if !slices.Contains(owners, id) {
			nonOwnerPIDs = append(nonOwnerPIDs, id)
		}
	}
	var topicIDs []int64
	if in.TopicID != nil {
		topicIDs = append(topicIDs, *in.TopicID)
	}
	if in.Message != nil && in.Message.TopicID != nil && !slices.Contains(topicIDs, *in.Message.TopicID) {
		topicIDs = append(topicIDs, *in.Message.TopicID)
	}
	since, err := d.openActivitySince(ctx, in.Channel, in.Message, in.Now)
	if err != nil {
		return err
	}
	candidates, err := d.openActivityCandidates(ctx, nonOwnerPIDs, topicIDs, in.Channel.ID, since, in.Translator)
	if err != nil {
		return err
	}
	var exclude []int64
	if in.Message != nil {
		exclude = []int64{in.Message.ID}
	}
	cid := in.Channel.ID
	selected := core.SelectActivity(candidates, core.ActivitySelection{
		PersonIDs: nonOwnerPIDs, TopicIDs: topicIDs, ChannelID: &cid, SinceISO: &since,
		ExcludeIDs: exclude, OwnerIDs: owners, Mode: core.ActivityModePreview,
	})
	out.ActivityPreview = core.PreviewActivity(selected, core.ActivityPreviewMax, func(iso string) string {
		if parsed, perr := core.ParseUTC(iso); perr == nil {
			return core.LocalISO(parsed, in.Location)
		}
		return iso
	}, func(id int64) string { return fmt.Sprintf("%s message show %d", in.Translator.Prog, id) })
	out.FreshnessReport, err = d.collectionFreshness(ctx, in.Now, in.Location, in.FreshnessMin,
		in.SupportsChats, in.Translator)
	if err != nil {
		return err
	}
	return d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT COALESCE(MAX(id), 0) AS max_id FROM message")
		if err != nil || row == nil {
			return err
		}
		if maxID, ok := mapInt(row, "max_id"); ok {
			out.ActivityMaxID = &maxID
		}
		return nil
	})
}

func (d *DB) openActivitySince(ctx context.Context, channel PreflightChannelFull, msg *PreflightMessageRow,
	now string) (string, error) {
	if msg != nil {
		return msg.ReceivedAt, nil
	}
	isPseudo := channel.Ref == core.NewMailChannelRef || core.IsNewChatRef(channel.Ref)
	if !isPseudo {
		since := ""
		if err := d.readConn(ctx, func(c *sql.Conn) error {
			row, err := oneRow(ctx, c, "SELECT MAX(recu_le) AS dernier FROM message WHERE canal_id=?", channel.ID)
			if err == nil && row != nil {
				since = rowString(row, "dernier")
			}
			return err
		}); err != nil {
			return "", err
		}
		if since != "" {
			return since, nil
		}
	}
	return core.RecentWindowStart(now, core.RecentActivityDays)
}

func (d *DB) openActivityCandidates(ctx context.Context, pids, topicIDs []int64, channelID int64,
	since string, tr *core.Translator) ([]core.ActivityCandidate, error) {
	if len(pids) == 0 && len(topicIDs) == 0 {
		return nil, nil
	}
	query, params, err := openActivityQuerySQL(pids, topicIDs, channelID, since)
	if err != nil {
		return nil, err
	}
	return d.readActivityCandidates(ctx, query, params, tr)
}
