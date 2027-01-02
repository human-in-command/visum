// The day view neither scores nor sorts by importance: what is left out is counted, with its notice.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const briefCollectionDays = 7

const briefWarningPrefix = "avertissements : " //nolint:misspell // stored failure prefix, shared with Python

type BriefSourceLine struct {
	Connector string  `json:"connector"`
	AtLocal   *string `json:"at_local"`
}

type BriefDecisionLine struct {
	Decision string  `json:"decision"`
	Label    string  `json:"label"`
	Source   string  `json:"source"`
	Reason   *string `json:"reason,omitempty"`
}

type BriefAgendaLine struct {
	ID            int64              `json:"id"`
	StartLocal    *string            `json:"start_local"`
	EndLocal      *string            `json:"end_local"`
	Subject       *string            `json:"subject"`
	Organizer     *string            `json:"organizer"`
	AllDay        bool               `json:"all_day"`
	Cancelled     bool               `json:"cancelled"`
	Block         *bool              `json:"block,omitempty"`
	Decision      *BriefDecisionLine `json:"decision,omitempty"`
	ConflictsWith []int64            `json:"conflicts_with,omitempty"`
}

type BriefDraftLine struct {
	Proposal   int64   `json:"proposal"`
	Recipients *string `json:"recipients"`
	Note       string  `json:"note,omitempty"`
}

type BriefPointLine struct {
	Conversation        *int64            `json:"conversation"`
	Title               *string           `json:"title"`
	ChannelType         string            `json:"channel_type"`
	State               string            `json:"state"`
	Urgency             string            `json:"urgency"`
	Messages            int               `json:"messages"`
	LastMessage         BriefMessageLine  `json:"last_message"`
	OwnerLastWord       *BriefMessageLine `json:"owner_last_word,omitempty"`
	OwnerLastWordBefore bool              `json:"-"`
	Proposal            *int64            `json:"proposal,omitempty"`
	ToDo                *string           `json:"to_do,omitempty"`
	Ticket              *string           `json:"ticket,omitempty"`
}

type BriefCaseDayLine struct {
	CaseID int64  `json:"case_id"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

type BriefAwaitingLine struct {
	Conversation *int64  `json:"conversation"`
	Title        *string `json:"title"`
	AtLocal      *string `json:"at_local"`
}

type BriefToReadLine struct {
	Conversation *int64  `json:"conversation"`
	Title        *string `json:"title"`
}

type BriefRuleLine struct {
	ID     int64   `json:"id"`
	Text   string  `json:"text"`
	Source string  `json:"source"`
	ToSort bool    `json:"to_sort,omitempty"`
	EndsAt *string `json:"ends_at,omitempty"`
}

func briefRuleLineOf(rule core.StoredRule, loc *time.Location) BriefRuleLine {
	return BriefRuleLine{ID: rule.ID, Text: rule.Text, Source: rule.Source, ToSort: rule.ToSort,
		EndsAt: localPtr(rule.EndsAt, loc)}
}

type BriefDayResult struct {
	View                  string                 `json:"view"`
	Instruction           string                 `json:"instruction"`
	Onboarding            *core.OnboardingBlock  `json:"onboarding,omitempty"`
	NowLocal              *string                `json:"now"`
	LastCollected         []BriefSourceLine      `json:"last_collected"`
	Urgencies             []string               `json:"urgencies"`
	MoreUrgencies         *string                `json:"more_urgencies,omitempty"`
	Agenda                []BriefAgendaLine      `json:"agenda"`
	MoreMeetings          *string                `json:"more_meetings,omitempty"`
	OpenTotal             int                    `json:"open_total"`
	OpenPoints            []BriefPointLine       `json:"open_points"`
	MoreOpenPoints        *string                `json:"more_open_points,omitempty"`
	DeferredQualification *DeferredQualification `json:"deferred_qualification,omitempty"`
	Cases                 []BriefCaseDayLine     `json:"cases,omitempty"`
	MoreCases             *string                `json:"more_cases,omitempty"`
	FollowUps             []SuiteEntry           `json:"follow_ups,omitempty"`
	MoreFollowUps         *string                `json:"more_follow_ups,omitempty"`
	ClosedNoReply         []NoReplyEntry         `json:"closed_no_reply,omitempty"`
	MoreClosedNoReply     *string                `json:"more_closed_no_reply,omitempty"`
	Awaiting              []BriefAwaitingLine    `json:"awaiting,omitempty"`
	MoreAwaiting          *string                `json:"more_awaiting,omitempty"`
	ToRead                []BriefToReadLine      `json:"to_read,omitempty"`
	MoreToRead            *string                `json:"more_to_read,omitempty"`
	Drafts                []BriefDraftLine       `json:"drafts"`
	MoreDrafts            *string                `json:"more_drafts,omitempty"`
	SentToday             []BriefSentLine        `json:"sent_today,omitempty"`
	MoreSentToday         *string                `json:"more_sent_today,omitempty"`
	Rules                 []BriefRuleLine        `json:"rules"`
	MoreRules             *string                `json:"more_rules,omitempty"`
	InFull                string                 `json:"in_full"`
}

func briefCollectionLines(rows []map[string]any, loc *time.Location) []BriefSourceLine {
	passes := make([]core.CollectionPass, 0, len(rows))
	for _, row := range rows {
		passes = append(passes, core.CollectionPass{
			Connector: rowString(row, "connecteur"), FinishedAt: textPtr(row, "fin"),
		})
	}
	lines := make([]BriefSourceLine, 0, len(passes))
	for _, pass := range core.FilterRelevantCollectionPasses(passes, nil) {
		line := BriefSourceLine{Connector: pass.Connector}
		if pass.FinishedAt != nil {
			line.AtLocal = localPtr(*pass.FinishedAt, loc)
		}
		lines = append(lines, line)
	}
	return lines
}

func (d *DB) BriefDay(ctx context.Context, nowISO string, loc *time.Location, tr *core.Translator) (BriefDayResult, error) {
	return d.BriefDayIn(ctx, nowISO, loc, tr, nil)
}

// The collection, wake-ups, mandates and put-off qualifications belong to no space, so --space never cuts them.
func (d *DB) BriefDayIn(ctx context.Context, nowISO string, loc *time.Location, tr *core.Translator,
	scope *core.SpaceScope) (BriefDayResult, error) {
	result := BriefDayResult{
		View: "today", Instruction: tr.AdviseText(tr.T("msg.brief.instruction")), NowLocal: localPtr(nowISO, loc),
		LastCollected: []BriefSourceLine{}, Urgencies: []string{}, Agenda: []BriefAgendaLine{},
		OpenPoints: []BriefPointLine{}, Drafts: []BriefDraftLine{}, Rules: []BriefRuleLine{}, InFull: tr.AdviseText(tr.T("msg.brief.in_full")),
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		since := ""
		if now, err := core.ParseUTC(nowISO); err == nil {
			since = core.ToUTCISO(now.AddDate(0, 0, -briefCollectionDays))
		}
		passRows, err := rowMap(ctx, c,
			"SELECT connecteur, MAX(fin) AS fin FROM passe WHERE mode<>'a_sec' AND erreurs IS NULL AND fin>? "+
				"GROUP BY connecteur ORDER BY fin DESC", since) //nolint:misspell // stored pass mode, shared with Python
		if err != nil {
			return err
		}
		result.LastCollected = briefCollectionLines(passRows, loc)
		urgencies, deferred, err := d.briefUrgencies(ctx, c, nowISO, loc, tr, scope)
		if err != nil {
			return err
		}
		result.Urgencies, result.MoreUrgencies = briefListCut(urgencies, core.ViewUrgencies, tr)
		result.DeferredQualification = deferred
		agenda, err := briefAgendaOfDay(ctx, c, nowISO, loc, scope)
		if err != nil {
			return err
		}
		result.Agenda, result.MoreMeetings = briefListCut(agenda, core.ViewMeetingsOfDay, tr)
		draftRows, err := rowMap(ctx, c, briefDayDraftsSQL())
		if err != nil {
			return err
		}
		drafts := []BriefDraftLine{}
		for _, row := range scopedRows(draftRows, "canal_id", scope) {
			where := textPtr(row, "destinataires")
			if where == nil {
				where = textPtr(row, "titre")
			}
			drafts = append(drafts, BriefDraftLine{Proposal: mustInt(row, "id"), Recipients: where})
		}
		result.Drafts, result.MoreDrafts = briefListCut(drafts, core.ViewShortList, tr)
		if err := noteBriefDrafts(ctx, c, result.Drafts, draftRows, d.keyCaller, loc, tr); err != nil {
			return err
		}
		sent, err := briefSentOfDay(ctx, c, nowISO, loc, scope)
		if err != nil {
			return err
		}
		result.SentToday, result.MoreSentToday = briefListCut(sent, core.ViewShortList, tr)
		targets := core.RuleTargetSet{}
		if scope != nil {
			targets.Space = []int64{scope.ID}
		}
		rules, moreRules, err := briefRulesFor(ctx, c, "resuming", targets, nowISO, loc, tr)
		if err != nil {
			return err
		}
		result.Rules = rules
		result.MoreRules = moreRules
		return nil
	})
	if err != nil {
		return BriefDayResult{}, err
	}
	if err := d.briefDayTriage(ctx, nowISO, loc, tr, scope, &result); err != nil {
		return BriefDayResult{}, err
	}
	return result, nil
}

// Proposals of sealed conversations or sealed messages are hidden (#695).
func briefDayDraftsSQL() string {
	return "SELECT p.id, p.canal_id, p.cree_le, p.destinataires, c.titre FROM proposition p LEFT JOIN canal c ON c.id=p.canal_id " +
		"WHERE p.etat='ouverte' AND p.action='propose' AND " + unsealedProposalCondition("p") + " ORDER BY p.id DESC"
}

func (d *DB) briefDayTriage(ctx context.Context, nowISO string, loc *time.Location, tr *core.Translator,
	scope *core.SpaceScope, result *BriefDayResult) error {
	pairs, err := d.TriageList(ctx, TriageOptions{})
	if err != nil {
		return err
	}
	pairs = scopedPairs(pairs, scope)
	opts := ToHandleOptions{NowISO: nowISO, Location: loc, Translator: tr, Limit: len(pairs), Space: scope}
	view, err := d.conversationsView(ctx, pairs, opts, true)
	if err != nil {
		return err
	}
	block, _ := d.OnboardingBlockGuarded(ctx, nowISO, loc, tr)
	result.Onboarding = block
	ouverts := []ToHandleConversation{}
	for _, name := range []string{core.ConversationSectionToHandle, core.ConversationSectionFirstContacts, core.ConversationSectionToConfirm} {
		ouverts = append(ouverts, view.Sections[name]...)
	}
	result.OpenTotal = len(ouverts)
	shown, more := briefListCut(ouverts, core.ViewOpenPoints, tr)
	result.MoreOpenPoints = more
	result.FollowUps, result.MoreFollowUps = briefListCut(view.Suites, core.ViewShortList, tr)
	result.ClosedNoReply, result.MoreClosedNoReply = briefListCut(view.ClosedNoReply, core.ViewShortList, tr)
	toRead := []BriefToReadLine{}
	for _, entry := range view.Sections[core.ConversationSectionToRead] {
		toRead = append(toRead, BriefToReadLine{Conversation: entry.Conversation, Title: entry.Title})
	}
	result.ToRead, result.MoreToRead = briefListCut(toRead, core.ViewShortList, tr)
	sinceISO := ""
	if now, perr := core.ParseUTC(nowISO); perr == nil {
		sinceISO = core.ToUTCISO(now.AddDate(0, 0, -30))
	}
	awaiting, err := d.ToHandleAwaiting(ctx, sinceISO, opts)
	if err != nil {
		return err
	}
	attente := []BriefAwaitingLine{}
	for i := len(awaiting.Entries) - 1; i >= 0; i-- {
		entry := awaiting.Entries[i]
		at := localPtr(textValue(entry.LastAt), loc)
		attente = append(attente, BriefAwaitingLine{Conversation: &entry.Conversation, Title: entry.Title, AtLocal: at})
	}
	result.Awaiting, result.MoreAwaiting = briefListCut(attente, core.ViewWaitingConversations, tr)
	err = d.readConn(ctx, func(c *sql.Conn) error {
		for _, entry := range shown {
			point, err := briefPointLineOf(ctx, c, entry, loc, tr)
			if err != nil {
				return err
			}
			result.OpenPoints = append(result.OpenPoints, point)
		}
		caseRows, err := waitingCaseRows(ctx, c, scope)
		if err != nil {
			return err
		}
		cases := briefDayCases(caseRows, nowISO, loc)
		result.Cases, result.MoreCases = briefListCut(cases, core.ViewCasesShown, tr)
		return nil
	})
	return err
}

type CoverageFilters struct {
	Space    *string
	Category *string
	Account  *string
	Tool     *string
}

type CoverageAccountLine struct {
	Account           string
	Provider          string
	CoveredSinceLocal *string
}

type CollectionCoverageBlock struct {
	Accounts []CoverageAccountLine
	Warning  string
}

const coverageRecentDays = 90

func coverageFold(value *string) string {
	if value == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(*value))
}

// nil when no account is flagged.
func (d *DB) CollectionCoverage(ctx context.Context, filters CoverageFilters, sinceISO *string, nowISO string, loc *time.Location, tr *core.Translator) (*CollectionCoverageBlock, error) {
	accounts := []core.CoverageAccount{}
	locals := map[string]*string{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := coverageAccountRows(ctx, c, filters)
		if err != nil {
			return err
		}
		for _, row := range rows {
			account := core.CoverageAccount{Account: rowString(row, "compte"), Provider: rowString(row, "provider")}
			if since := rowString(row, "couvert_depuis"); since != "" {
				if parsed, perr := core.ParseUTC(since); perr == nil {
					account.CoveredSince = &parsed
					locals[account.Account] = localPtr(since, loc)
				}
			}
			accounts = append(accounts, account)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var sinceTime, nowTime *time.Time
	if sinceISO != nil && *sinceISO != "" {
		if parsed, perr := core.ParseUTC(*sinceISO); perr == nil {
			sinceTime = &parsed
		}
	}
	if parsed, perr := core.ParseUTC(nowISO); perr == nil {
		nowTime = &parsed
	}
	flagged := core.FlaggedCoverageAccounts(accounts, sinceTime, nowTime, coverageRecentDays)
	if len(flagged) == 0 {
		return nil, nil
	}
	block := &CollectionCoverageBlock{}
	details := []string{}
	for _, account := range flagged {
		local := locals[account.Account]
		block.Accounts = append(block.Accounts, CoverageAccountLine{Account: account.Account, Provider: account.Provider, CoveredSinceLocal: local})
		day := ""
		if local != nil && len(*local) >= 10 {
			day = (*local)[:10]
		}
		details = append(details, fmt.Sprintf("%s: %s", account.Account, day))
	}
	block.Warning = ruleTranslator(tr).T("msg.services_recherche.coverage_partial", core.StringParam("details", strings.Join(details, ", ")))
	return block, nil
}

const coverageMinReceivedSQL = "MIN((SELECT m.recu_le FROM message m WHERE m.canal_id=c.id AND m.recu_le IS NOT NULL ORDER BY m.recu_le LIMIT 1)) AS couvert_depuis"

func coverageAccountRows(ctx context.Context, c *sql.Conn, filters CoverageFilters) ([]map[string]any, error) {
	where := []string{"cp.actif=1"}
	params := []any{}
	if filters.Space != nil && strings.TrimSpace(*filters.Space) != "" {
		cond, args := spaceSQLCondition(*filters.Space)
		where = append(where, cond)
		params = append(params, args...)
	}
	if folded := coverageFold(filters.Category); folded != "" {
		where = append(where, "lower(e.categorie)=?")
		params = append(params, folded)
	}
	if folded := coverageFold(filters.Account); folded != "" {
		where = append(where, "(lower(cp.slug)=? OR lower(cp.identifiant)=?)")
		params = append(params, folded, folded)
	}
	toolJoin := ""
	if folded := coverageFold(filters.Tool); folded != "" {
		toolJoin = " AND lower(c.outil)=?"
		params = append(params, folded)
	}
	rows, err := rowMap(ctx, c, "SELECT cp.slug AS compte, cp.provider, "+coverageMinReceivedSQL+
		" FROM compte cp LEFT JOIN espace e ON e.id=cp.espace_id LEFT JOIN canal c ON c.compte_id=cp.id"+toolJoin+
		" WHERE "+strings.Join(where, " AND ")+" GROUP BY cp.id ORDER BY cp.id", params...)
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 || coverageFold(filters.Space) != "" || coverageFold(filters.Category) != "" || coverageFold(filters.Account) != "" {
		return rows, nil
	}
	whereC := []string{"c.compte_id IS NULL"}
	paramsC := []any{}
	if folded := coverageFold(filters.Tool); folded != "" {
		whereC = append(whereC, "lower(c.outil)=?")
		paramsC = append(paramsC, folded)
	}
	return rowMap(ctx, c, "SELECT c.systeme AS compte, c.systeme AS provider, "+coverageMinReceivedSQL+
		" FROM canal c WHERE "+strings.Join(whereC, " AND ")+" GROUP BY c.systeme ORDER BY c.systeme", paramsC...)
}

// The warning when the calendar was never read or last read over six hours ago; "" when fresh.
func (d *DB) AgendaAnchorWarning(ctx context.Context, nowISO string, loc *time.Location, tr *core.Translator) (string, error) {
	translator := ruleTranslator(tr)
	var warning string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT MAX(vu_le) AS m FROM evenement WHERE debut<?", agendaCollectionEnd(nowISO, loc))
		if err != nil {
			return err
		}
		anchor := ""
		if row != nil {
			anchor = rowString(row, "m")
		}
		if anchor == "" {
			warning = translator.T("msg.services_agenda.calendar_never_read")
			return nil
		}
		anchorTime, err := core.ParseUTC(anchor)
		if err != nil {
			return err
		}
		now, err := core.ParseUTC(nowISO)
		if err != nil {
			return err
		}
		if now.Sub(anchorTime) > 6*time.Hour {
			warning = translator.T("msg.services_agenda.calendar_stale", core.StringParam("at", textValue(localPtr(anchor, loc))))
		}
		return nil
	})
	return warning, err
}

func indexOfString(values []string, want string) int {
	for i, value := range values {
		if value == want {
			return i
		}
	}
	return len(values)
}
