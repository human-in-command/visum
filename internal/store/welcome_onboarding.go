// Read-only and derived, no migration: a source's commissioning date is its earliest measured existence.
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

// The account id is 0 when the source has no account.
type onboardingSourceKey struct {
	accountID int64
	system    string
}

type onboardingCounts struct {
	messages        int
	people          int
	initialHistory  int
	peopleToQualify int
	groupsToDecide  int
}

// nil when nothing is pending.
func (d *DB) OnboardingBlock(ctx context.Context, nowISO string, loc *time.Location, tr *core.Translator) (*core.OnboardingBlock, error) {
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, err
	}
	var block *core.OnboardingBlock
	err = d.readConn(ctx, func(c *sql.Conn) error {
		sources, err := onboardingSources(ctx, c, nowISO, now, loc)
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

// A failing part never stops `welcome` or `to-handle`: it becomes a warning.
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

type onboardingCandidate struct {
	key               onboardingSourceKey
	name              string
	commissionedAt    string
	commissionedLocal string
	passes            int
	hasChannels       bool
	hasGroups         bool
}

func onboardingSources(ctx context.Context, c *sql.Conn, nowISO string, now time.Time, loc *time.Location) ([]core.OnboardingSource, error) {
	passes, channels, err := onboardingDates(ctx, c)
	if err != nil {
		return nil, err
	}
	accounts, err := onboardingAccounts(ctx, c)
	if err != nil {
		return nil, err
	}
	candidates, inWindow, needCounts, needGroups := onboardingInWindowCandidates(passes, channels, accounts, now, loc)
	if len(candidates) == 0 {
		return []core.OnboardingSource{}, nil
	}
	var counts map[onboardingSourceKey]*onboardingCounts
	if needCounts {
		counts, err = onboardingCountsOf(ctx, c, inWindow)
		if err != nil {
			return nil, err
		}
		if needGroups && onboardingHasGroupMessages(candidates, counts) {
			if err := onboardingGroups(ctx, c, nowISO, counts); err != nil {
				return nil, err
			}
		}
	}
	list := make([]onboardingMeasured, 0, len(candidates))
	for _, cand := range candidates {
		list = append(list, onboardingMeasured{
			commissionedAt: cand.commissionedAt,
			source:         onboardingSourceOf(cand.name, cand.key.system, cand.commissionedLocal, cand.passes, counts[cand.key]),
		})
	}
	return sortedOnboardingSources(list), nil
}

func onboardingInWindowCandidates(passes map[onboardingSourceKey]onboardingPass, channels map[onboardingSourceKey]onboardingChannelDate,
	accounts map[int64]onboardingAccount, now time.Time, loc *time.Location) ([]onboardingCandidate, map[onboardingSourceKey]bool, bool, bool) {
	candidates := []onboardingCandidate{}
	inWindow := map[onboardingSourceKey]bool{}
	needCounts, needGroups := false, false
	for key := range onboardingKeys(passes, channels, accounts) {
		account, hasAccount := accounts[key.accountID]
		if key.accountID != 0 && (!hasAccount || !account.active) {
			continue // unknown or disconnected account: never prompt for it
		}
		own := hasAccount && key.accountID != 0
		pass := passes[key]
		created, name := "", key.system
		if own {
			created = account.created
			if account.slug != "" {
				name = account.slug
			}
		}
		ch, hasCh := channels[key]
		commissioned := earliestDate(pass.debut, created, ch.created)
		commissionedLocal := textValue(localPtr(commissioned, loc))
		if age, ok := core.OnboardingAgeDays(commissionedLocal, now); !ok || age > core.OnboardingWindowDays {
			continue
		}
		candidates = append(candidates, onboardingCandidate{
			key: key, name: name, commissionedAt: commissioned, commissionedLocal: commissionedLocal,
			passes: pass.count, hasChannels: hasCh, hasGroups: ch.hasGroup,
		})
		inWindow[key] = true
		if hasCh {
			needCounts = true
		}
		if ch.hasGroup {
			needGroups = true
		}
	}
	return candidates, inWindow, needCounts, needGroups
}

func onboardingHasGroupMessages(candidates []onboardingCandidate, counts map[onboardingSourceKey]*onboardingCounts) bool {
	for _, cand := range candidates {
		if cand.hasGroups && counts[cand.key] != nil && counts[cand.key].messages > 0 {
			return true
		}
	}
	return false
}

type onboardingMeasured struct {
	source         core.OnboardingSource
	commissionedAt string // UTC ISO, the sort key of the reference
}

func onboardingKeys(passes map[onboardingSourceKey]onboardingPass, channels map[onboardingSourceKey]onboardingChannelDate, accounts map[int64]onboardingAccount) map[onboardingSourceKey]bool {
	keys := map[onboardingSourceKey]bool{}
	for key := range passes {
		keys[key] = true
	}
	for key := range channels {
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
	return keys
}

func earliestDate(candidates ...string) string {
	earliest := ""
	for _, date := range candidates {
		if date != "" && (earliest == "" || date < earliest) {
			earliest = date
		}
	}
	return earliest
}

func onboardingSourceOf(name, connector, commissionedLocal string, passes int, measure *onboardingCounts) core.OnboardingSource {
	if measure == nil {
		measure = &onboardingCounts{}
	}
	return core.OnboardingSource{
		Account: name, Connector: connector,
		CommissionedAt:  commissionedLocal,
		Passes:          passes,
		Messages:        measure.messages,
		InitialHistory:  measure.initialHistory,
		People:          measure.people,
		PeopleToQualify: measure.peopleToQualify,
		GroupsToDecide:  measure.groupsToDecide,
	}
}

func sortedOnboardingSources(list []onboardingMeasured) []core.OnboardingSource {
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
	return out
}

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

type onboardingChannelDate struct {
	created  string
	hasGroup bool
}

func onboardingDates(ctx context.Context, c *sql.Conn) (map[onboardingSourceKey]onboardingPass, map[onboardingSourceKey]onboardingChannelDate, error) {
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
		"SELECT compte_id, systeme, MIN(cree_le) AS cree, MAX(CASE WHEN type IN ('chat_groupe','canal_equipe') THEN 1 ELSE 0 END) AS has_group FROM canal GROUP BY compte_id, systeme")
	if err != nil {
		return nil, nil, err
	}
	channels := map[onboardingSourceKey]onboardingChannelDate{}
	for _, row := range channelRows {
		key, ok := sourceKeyOf(mustInt(row, "compte_id"), rowString(row, "systeme"))
		if !ok {
			continue
		}
		created := rowString(row, "cree_le")
		if created == "" {
			created = rowString(row, "cree")
		}
		hasGroup := mustInt(row, "has_group") != 0
		current, seen := channels[key]
		if !seen {
			channels[key] = onboardingChannelDate{created: created, hasGroup: hasGroup}
			continue
		}
		if created != "" && (current.created == "" || created < current.created) {
			current.created = created
		}
		current.hasGroup = current.hasGroup || hasGroup
		channels[key] = current
	}
	return passes, channels, nil
}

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

func onboardingCountsOf(ctx context.Context, c *sql.Conn, inWindow map[onboardingSourceKey]bool) (map[onboardingSourceKey]*onboardingCounts, error) {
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
	msgRows, err := rowMap(ctx, c,
		"SELECT c.compte_id, c.systeme, COUNT(*) AS n FROM message m JOIN canal c ON c.id=m.canal_id GROUP BY c.compte_id, c.systeme")
	if err != nil {
		return nil, err
	}
	hasMessages := false
	for _, row := range msgRows {
		key, ok := sourceKeyOf(mustInt(row, "compte_id"), rowString(row, "systeme"))
		n := mustInt(row, "n")
		add(key, ok, func(e *onboardingCounts) { e.messages += int(n) })
		if ok && n > 0 && (inWindow == nil || inWindow[key]) {
			hasMessages = true
		}
	}
	if !hasMessages {
		return out, nil
	}
	attributes := []string{"fonction", "lien_titulaire", "organisation", "relation", "role"} //nolint:misspell // stored fact attributes, shared with Python
	args := make([]any, len(attributes))
	for i, attribute := range attributes {
		args[i] = attribute
	}
	peopleRows, err := rowMap(ctx, c, `WITH sources AS (
        SELECT DISTINCT compte_id, systeme FROM canal
    )
    SELECT s.compte_id, s.systeme, COUNT(*) AS people,
        COALESCE(SUM(CASE
            WHEN pe.archive_le IS NULL AND pe.nature NOT IN ('machine','liste')
              AND NOT (
                COALESCE((SELECT niveau FROM main.confiance cf WHERE cf.personne_id=pe.id AND cf.valide_au IS NULL
                   ORDER BY cf.id DESC LIMIT 1), 'a_qualifier') <> 'a_qualifier'
                AND EXISTS (SELECT 1 FROM main.fait_personne f WHERE f.personne_id=pe.id
                              AND f.valide_au IS NULL AND f.attribut IN (`+placeHolders(len(attributes))+`)))
            THEN 1 ELSE 0 END), 0) AS to_qualify
    FROM sources s
    CROSS JOIN personne pe
    WHERE pe.est_titulaire=0
      AND EXISTS (
        SELECT 1 FROM message m JOIN canal c ON c.id=m.canal_id
        WHERE m.auteur_personne_id=pe.id AND c.compte_id IS s.compte_id AND c.systeme=s.systeme
      )
    GROUP BY s.compte_id, s.systeme`, args...)
	if err != nil {
		return nil, err
	}
	for _, row := range peopleRows {
		key, ok := sourceKeyOf(mustInt(row, "compte_id"), rowString(row, "systeme"))
		add(key, ok, func(e *onboardingCounts) {
			e.people += int(mustInt(row, "people"))
			e.peopleToQualify += int(mustInt(row, "to_qualify"))
		})
	}
	histRows, err := rowMap(ctx, c,
		"SELECT c.compte_id, c.systeme, COUNT(DISTINCT m.id) AS n FROM message_statut ms "+
			"CROSS JOIN message m ON m.id=ms.message_id CROSS JOIN canal c ON c.id=m.canal_id "+
			"WHERE ms.raison IN (?,?) AND m.statut='clos' GROUP BY c.compte_id, c.systeme",
		"seeding", "amorçage") //nolint:misspell // stored closure reasons, shared with Python
	if err != nil {
		return nil, err
	}
	for _, row := range histRows {
		key, ok := sourceKeyOf(mustInt(row, "compte_id"), rowString(row, "systeme"))
		add(key, ok, func(e *onboardingCounts) { e.initialHistory += int(mustInt(row, "n")) })
	}
	return out, nil
}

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

type UndecidedGroup struct {
	ChannelID int64
	Title     *string
	Type      string
	Ref       *string
	AccountID *int64
	TopicID   *int64
	Messages  int64
}

var undecidedGroupsSQL = `SELECT c.id AS canal_id, c.titre, c.type AS canal_type, c.ref_externe, c.compte_id,
    (SELECT s.sujet_id FROM message s WHERE s.canal_id=c.id AND (s.sujet_id IS NOT NULL OR s.dossier_id IS NOT NULL)
     ORDER BY s.recu_le DESC, s.id DESC LIMIT 1) AS sujet_id, COUNT(*) AS messages
    FROM canal c CROSS JOIN message m ON m.canal_id=c.id WHERE c.type IN ('chat_groupe','canal_equipe') AND +m.emetteur='autrui' AND m.recu_le>=? AND ` + unsealedMessageCondition("m") +
	` GROUP BY c.id ORDER BY messages DESC, c.id`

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

// The cut is at 40 runes.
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
