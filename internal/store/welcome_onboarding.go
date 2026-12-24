// The onboarding state read from the database (ported from
// `assistant/services_mise_en_service.py`): the measured sources of `welcome` and
// `to-handle`, and the undecided groups of `services_suivi` they count. Strictly read-only
// and derived, no migration: a source's commissioning date is its earliest measured
// existence, and every count is measured in SQL, never per person.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// onboardingSourceKey is `(account id or 0, system)` of a source.
type onboardingSourceKey struct {
	accountID int64
	system    string
}

// onboardingCounts are the measured counts of one source.
type onboardingCounts struct {
	messages        int
	people          int
	initialHistory  int
	peopleToQualify int
	groupsToDecide  int
}

// OnboardingBlock is `services_mise_en_service.bloc`, or nil when nothing is pending.
func (d *DB) OnboardingBlock(ctx context.Context, nowISO string, loc *time.Location, tr *core.Translator) (*core.OnboardingBlock, error) {
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, err
	}
	var block *core.OnboardingBlock
	err = d.readConn(ctx, func(c *sql.Conn) error {
		sources, err := onboardingSources(ctx, c, nowISO, loc)
		if err != nil {
			return err
		}
		virgin, err := onboardingVirgin(ctx, c, loc)
		if err != nil {
			return err
		}
		block = core.EvaluateOnboarding(ruleTranslator(tr), sources, now, virgin, core.OnboardingWindowDays)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the onboarding state: %w", err)
	}
	return block, nil
}

// OnboardingBlockGuarded is the block as `welcome` and `to-handle` show it: a failing part
// never stops the command, it becomes a warning (`_essayer`).
func (d *DB) OnboardingBlockGuarded(ctx context.Context, nowISO string, loc *time.Location, tr *core.Translator) (*core.OnboardingBlock, string) {
	block, err := d.OnboardingBlock(ctx, nowISO, loc, tr)
	if err == nil {
		return block, ""
	}
	translator := ruleTranslator(tr)
	detail := fmt.Sprintf("%T: %s", err, err.Error())
	if runes := []rune(detail); len(runes) > 120 {
		detail = string(runes[:120])
	}
	return nil, translator.T("msg.services_brief.part_missing",
		core.StringParam("partie", translator.Name("keys", "mise_en_service")),
		core.StringParam("erreur", detail))
}

// onboardingSources measures every source (`_sources`).
func onboardingSources(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location) ([]core.OnboardingSource, error) {
	passes, channelDates, err := onboardingDates(ctx, c)
	if err != nil {
		return nil, err
	}
	accounts, err := onboardingAccounts(ctx, c)
	if err != nil {
		return nil, err
	}
	counts, err := onboardingCountsOf(ctx, c)
	if err != nil {
		return nil, err
	}
	if err := onboardingGroups(ctx, c, nowISO, counts); err != nil {
		return nil, err
	}
	keys := map[onboardingSourceKey]bool{}
	for key := range passes {
		keys[key] = true
	}
	for key := range channelDates {
		keys[key] = true
	}
	for key := range counts {
		keys[key] = true
	}
	for id, account := range accounts {
		if !account.active {
			continue
		}
		if key, ok := sourceKeyOf(id, account.provider); ok {
			keys[key] = true
		}
	}
	type measured struct {
		source         core.OnboardingSource
		commissionedAt string // UTC ISO, the sort key of the reference
	}
	list := []measured{}
	for key := range keys {
		account, hasAccount := accounts[key.accountID]
		if key.accountID != 0 && (!hasAccount || !account.active) {
			continue // unknown or disconnected account: never prompt for it
		}
		pass := passes[key]
		dates := []string{}
		if pass.debut != "" {
			dates = append(dates, pass.debut)
		}
		if hasAccount && key.accountID != 0 && account.created != "" {
			dates = append(dates, account.created)
		}
		if channelDates[key] != "" {
			dates = append(dates, channelDates[key])
		}
		commissioned := ""
		if len(dates) > 0 {
			sort.Strings(dates)
			commissioned = dates[0]
		}
		measure := counts[key]
		if measure == nil {
			measure = &onboardingCounts{}
		}
		name := key.system
		if hasAccount && key.accountID != 0 && account.slug != "" {
			name = account.slug
		}
		list = append(list, measured{
			commissionedAt: commissioned,
			source: core.OnboardingSource{
				Account: name, Connector: key.system,
				CommissionedAt:  textValue(localPtr(commissioned, loc)),
				Passes:          pass.count,
				Messages:        measure.messages,
				InitialHistory:  measure.initialHistory,
				People:          measure.people,
				PeopleToQualify: measure.peopleToQualify,
				GroupsToDecide:  measure.groupsToDecide,
			},
		})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].commissionedAt != list[j].commissionedAt {
			return list[i].commissionedAt < list[j].commissionedAt
		}
		return list[i].source.Account < list[j].source.Account
	})
	out := make([]core.OnboardingSource, len(list))
	for i, entry := range list {
		out[i] = entry.source
	}
	return out, nil
}

// sourceKeyOf folds a label to its base system (`_cle_source`).
func sourceKeyOf(accountID int64, label string) (onboardingSourceKey, bool) {
	system, ok := core.SystemFromLabel(label)
	if !ok {
		return onboardingSourceKey{}, false
	}
	if accountID < 0 {
		accountID = 0
	}
	return onboardingSourceKey{accountID: accountID, system: system}, true
}

type onboardingPass struct {
	debut string
	count int
}

type onboardingAccount struct {
	slug     string
	provider string
	created  string
	active   bool
}

// onboardingDates reads the grouped first-pass and first-channel dates (`_cles_sources`).
func onboardingDates(ctx context.Context, c *sql.Conn) (map[onboardingSourceKey]onboardingPass, map[onboardingSourceKey]string, error) {
	passRows, err := rowMap(ctx, c,
		"SELECT connecteur, compte_id, MIN(debut) AS debut, COUNT(*) AS n FROM passe WHERE mode<>'a_sec' GROUP BY connecteur, compte_id")
	if err != nil {
		return nil, nil, err
	}
	passes := map[onboardingSourceKey]onboardingPass{}
	for _, row := range passRows {
		key, ok := sourceKeyOf(mustInt(row, "compte_id"), rowString(row, "connecteur"))
		if !ok {
			continue
		}
		current, seen := passes[key]
		debut := rowString(row, "debut")
		if !seen {
			passes[key] = onboardingPass{debut: debut, count: int(mustInt(row, "n"))}
			continue
		}
		if debut != "" && (current.debut == "" || debut < current.debut) {
			current.debut = debut
		}
		current.count += int(mustInt(row, "n"))
		passes[key] = current
	}
	channelRows, err := rowMap(ctx, c,
		"SELECT compte_id, systeme, MIN(cree_le) AS cree FROM canal GROUP BY compte_id, systeme")
	if err != nil {
		return nil, nil, err
	}
	channels := map[onboardingSourceKey]string{}
	for _, row := range channelRows {
		key, ok := sourceKeyOf(mustInt(row, "compte_id"), rowString(row, "systeme"))
		if !ok {
			continue
		}
		created := rowString(row, "cree_le")
		if created == "" {
			created = rowString(row, "cree")
		}
		current, seen := channels[key]
		if !seen {
			channels[key] = created
			continue
		}
		if created != "" && (current == "" || created < current) {
			channels[key] = created
		}
	}
	return passes, channels, nil
}

// onboardingAccounts reads every account row the base knows (`_comptes`).
func onboardingAccounts(ctx context.Context, c *sql.Conn) (map[int64]onboardingAccount, error) {
	rows, err := rowMap(ctx, c, "SELECT id, slug, provider, cree_le, actif FROM compte")
	if err != nil {
		return nil, err
	}
	out := make(map[int64]onboardingAccount, len(rows))
	for _, row := range rows {
		out[mustInt(row, "id")] = onboardingAccount{
			slug: rowString(row, "slug"), provider: rowString(row, "provider"),
			created: rowString(row, "cree_le"), active: mustInt(row, "actif") != 0,
		}
	}
	return out, nil
}

// onboardingCountsOf measures the per-source counts (`_comptages`).
func onboardingCountsOf(ctx context.Context, c *sql.Conn) (map[onboardingSourceKey]*onboardingCounts, error) {
	out := map[onboardingSourceKey]*onboardingCounts{}
	add := func(key onboardingSourceKey, ok bool, apply func(*onboardingCounts)) {
		if !ok {
			return
		}
		entry := out[key]
		if entry == nil {
			entry = &onboardingCounts{}
			out[key] = entry
		}
		apply(entry)
	}
	queries := []struct {
		sql   string
		args  []any
		apply func(*onboardingCounts, int64)
	}{
		{
			sql:   "SELECT c.compte_id, c.systeme, COUNT(*) AS n FROM message m JOIN canal c ON c.id=m.canal_id GROUP BY c.compte_id, c.systeme",
			apply: func(e *onboardingCounts, n int64) { e.messages += int(n) },
		},
		{
			sql: "SELECT c.compte_id, c.systeme, COUNT(DISTINCT m.auteur_personne_id) AS n FROM message m JOIN canal c ON c.id=m.canal_id " +
				"JOIN personne pe ON pe.id=m.auteur_personne_id WHERE pe.est_titulaire=0 GROUP BY c.compte_id, c.systeme",
			apply: func(e *onboardingCounts, n int64) { e.people += int(n) },
		},
		{
			sql: "SELECT c.compte_id, c.systeme, COUNT(DISTINCT m.id) AS n FROM message m JOIN canal c ON c.id=m.canal_id " +
				"JOIN message_statut ms ON ms.message_id=m.id WHERE m.statut='clos' AND ms.raison IN (?,?) GROUP BY c.compte_id, c.systeme",
			args:  []any{"seeding", "amorçage"}, //nolint:misspell // stored closure reasons, shared with Python
			apply: func(e *onboardingCounts, n int64) { e.initialHistory += int(n) },
		},
	}
	for _, query := range queries {
		rows, err := rowMap(ctx, c, query.sql, query.args...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			key, ok := sourceKeyOf(mustInt(row, "compte_id"), rowString(row, "systeme"))
			add(key, ok, func(e *onboardingCounts) { query.apply(e, mustInt(row, "n")) })
		}
	}
	attributes := []string{"fonction", "lien_titulaire", "organisation", "relation", "role"} //nolint:misspell // stored fact attributes, shared with Python
	args := make([]any, len(attributes))
	for i, attribute := range attributes {
		args[i] = attribute
	}
	rows, err := rowMap(ctx, c, `SELECT c.compte_id, c.systeme, COUNT(DISTINCT m.auteur_personne_id) AS n
        FROM message m JOIN canal c ON c.id=m.canal_id
        JOIN personne pe ON pe.id=m.auteur_personne_id
        WHERE pe.est_titulaire=0 AND pe.archive_le IS NULL AND pe.nature NOT IN ('machine','liste')
          AND NOT (
            (SELECT niveau FROM main.confiance cf WHERE cf.personne_id=pe.id AND cf.valide_au IS NULL
               ORDER BY cf.id DESC LIMIT 1) IS NOT NULL
            AND (SELECT niveau FROM main.confiance cf WHERE cf.personne_id=pe.id AND cf.valide_au IS NULL
               ORDER BY cf.id DESC LIMIT 1) <> 'a_qualifier'
            AND EXISTS (SELECT 1 FROM main.fait_personne f WHERE f.personne_id=pe.id
                          AND f.valide_au IS NULL AND f.attribut IN (`+placeHolders(len(attributes))+`)))
        GROUP BY c.compte_id, c.systeme`, args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		key, ok := sourceKeyOf(mustInt(row, "compte_id"), rowString(row, "systeme"))
		add(key, ok, func(e *onboardingCounts) { e.peopleToQualify += int(mustInt(row, "n")) })
	}
	return out, nil
}

// onboardingGroups counts the undecided groups onto their source (`_groupes_a_decider`).
func onboardingGroups(ctx context.Context, c *sql.Conn, nowISO string, counts map[onboardingSourceKey]*onboardingCounts) error {
	groups, err := undecidedGroups(ctx, c, nowISO)
	if err != nil {
		return err
	}
	if len(groups) == 0 {
		return nil
	}
	ids := make([]int64, len(groups))
	for i, group := range groups {
		ids[i] = group.ChannelID
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := rowMap(ctx, c,
		"SELECT id, compte_id, systeme FROM canal WHERE id IN ("+placeHolders(len(ids))+")", args...)
	if err != nil {
		return err
	}
	byID := map[int64]onboardingSourceKey{}
	for _, row := range rows {
		if key, ok := sourceKeyOf(mustInt(row, "compte_id"), rowString(row, "systeme")); ok {
			byID[mustInt(row, "id")] = key
		}
	}
	for _, group := range groups {
		key, ok := byID[group.ChannelID]
		if !ok {
			continue
		}
		entry := counts[key]
		if entry == nil {
			entry = &onboardingCounts{}
			counts[key] = entry
		}
		entry.groupsToDecide++
	}
	return nil
}

// onboardingVirgin is `_vierge_le`: the local creation date of a never-collected base.
func onboardingVirgin(ctx context.Context, c *sql.Conn, loc *time.Location) (string, error) {
	for _, table := range []string{"compte", "passe", "canal", "message"} {
		var n int64
		if err := c.QueryRowContext(ctx, "SELECT COUNT(*) AS n FROM "+table).Scan(&n); err != nil {
			return "", fmt.Errorf("count the %s rows: %w", table, err)
		}
		if n > 0 {
			return "", nil
		}
	}
	row, err := oneRow(ctx, c, "SELECT MIN(cree_le) AS d FROM reglage")
	if err != nil {
		return "", err
	}
	if row == nil {
		return "", nil
	}
	return textValue(localPtr(rowString(row, "d"), loc)), nil
}

// UndecidedGroup is one active group with no follow-up decision (`groupes_sans_decision`).
type UndecidedGroup struct {
	ChannelID int64
	Title     *string
	Type      string
	Ref       *string
	AccountID *int64
	TopicID   *int64
	Messages  int64
}

const undecidedGroupsSQL = `SELECT c.id AS canal_id, c.titre, c.type AS canal_type, c.ref_externe, c.compte_id,
    (SELECT s.sujet_id FROM message s WHERE s.canal_id=c.id AND (s.sujet_id IS NOT NULL OR s.dossier_id IS NOT NULL)
     ORDER BY s.recu_le DESC, s.id DESC LIMIT 1) AS sujet_id, COUNT(*) AS messages
    FROM canal c JOIN message m ON m.canal_id=c.id WHERE c.type IN ('chat_groupe','canal_equipe') AND m.emetteur='autrui' AND m.recu_le>=? GROUP BY c.id ORDER BY messages DESC, c.id`

// undecidedGroups is `services_suivi.groupes_sans_decision`.
func undecidedGroups(ctx context.Context, c *sql.Conn, nowISO string) ([]UndecidedGroup, error) {
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, err
	}
	since := core.ToUTCISO(now.AddDate(0, 0, -14))
	rows, err := rowMap(ctx, c, undecidedGroupsSQL, since)
	if err != nil {
		return nil, err
	}
	rules, _, err := triageFollowRules(ctx, c)
	if err != nil {
		return nil, err
	}
	reader, err := newFollowFacts(ctx, c)
	if err != nil {
		return nil, err
	}
	out := []UndecidedGroup{}
	for _, row := range rows {
		group := UndecidedGroup{
			ChannelID: mustInt(row, "canal_id"), Title: textPtr(row, "titre"),
			Type: rowString(row, "canal_type"), Ref: textPtr(row, "ref_externe"),
			AccountID: intPtr(row, "compte_id"), TopicID: intPtr(row, "sujet_id"),
			Messages: mustInt(row, "messages"),
		}
		features := core.FollowMessageFeatures{
			ChannelID: &group.ChannelID, ChannelType: group.Type,
			ExternalRef: textValue(group.Ref), TopicID: group.TopicID, AccountID: group.AccountID,
		}
		place, err := reader.place(ctx, c, features, nowISO)
		if err != nil {
			return nil, err
		}
		if !core.FollowGroupDecided(rules, features.WithStoredFacts(place)) {
			out = append(out, group)
		}
	}
	return out, nil
}

// undecidedGroupsLine is `services_suivi.ligne_groupes`, or "" when none.
func undecidedGroupsLine(groups []UndecidedGroup, tr *core.Translator) string {
	if len(groups) == 0 {
		return ""
	}
	names := make([]string, 0, minIntLocal(len(groups), 3))
	for _, group := range groups[:minIntLocal(len(groups), 3)] {
		names = append(names, fmt.Sprintf("%s (#%d)", groupTitle(group.Title), group.ChannelID))
	}
	command := fmt.Sprintf("`%s follow set --conversation %s --level %s --approval \"…\"`",
		tr.Prog, "ID", strings.Join(core.FollowLevels, "|"))
	return tr.T("msg.services_suivi.undecided_groups",
		core.IntParam("n", int64(len(groups))), core.IntParam("days", 14),
		core.StringParam("groups", strings.Join(names, ", ")), core.StringParam("command", command))
}

// groupTitle collapses whitespace and cuts at 40 runes (`_titre`).
func groupTitle(title *string) string {
	text := strings.Join(strings.Fields(textValue(title)), " ")
	runes := []rune(text)
	if len(runes) <= 40 {
		return text
	}
	return string(runes[:39]) + "…"
}

func minIntLocal(a, b int) int {
	if a < b {
		return a
	}
	return b
}
