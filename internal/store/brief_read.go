// The day view of `brief` (ported from `vue_jour` of `assistant/services_vues.py`): what is left to
// do today — last collection, urgencies, today's meetings, the open points of the shared triage
// list with their last messages, the cases that ask for something today, follow-ups, the matters
// closed without a reply, the conversations awaiting a third party, waiting drafts, deferred
// qualifications and the rules for resuming. Reading only, and it neither scores nor sorts by
// importance: what is left out is counted, with the notice that says so.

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

// briefCollectionDays is how far back the day view looks (`services_vues.JOURS_COLLECTE`).
const briefCollectionDays = 7

// briefWarningPrefix is the failures prefix that is only a warning (`collecte._PREFIXE_AVERTISSEMENTS`).
const briefWarningPrefix = "avertissements : " //nolint:misspell // stored failure prefix, shared with Python

// BriefSourceLine is one source last read to the end.
type BriefSourceLine struct {
	Connector string  `json:"connector"`
	AtLocal   *string `json:"at_local"`
}

// BriefDecisionLine is what was decided about a meeting (`_decision`).
type BriefDecisionLine struct {
	Decision string  `json:"decision"`
	Label    string  `json:"label"`
	Source   string  `json:"source"`
	Reason   *string `json:"reason,omitempty"`
}

// BriefAgendaLine is one meeting of the day (`_agenda`).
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

// BriefDraftLine is one open draft proposal.
type BriefDraftLine struct {
	Proposal   int64   `json:"proposal"`
	Recipients *string `json:"recipients"`
}

// BriefPointLine is one open point of the day view (`_point`): a conversation to handle with its
// last message, the owner's last word in it, an open draft and what was noted on its messages.
type BriefPointLine struct {
	Conversation  *int64            `json:"conversation"`
	Title         *string           `json:"title"`
	ChannelType   string            `json:"channel_type"`
	State         string            `json:"state"`
	Urgency       string            `json:"urgency"`
	Messages      int               `json:"messages"`
	LastMessage   BriefMessageLine  `json:"last_message"`
	OwnerLastWord *BriefMessageLine `json:"owner_last_word,omitempty"`
	Proposal      *int64            `json:"proposal,omitempty"`
	ToDo          *string           `json:"to_do,omitempty"`
	Ticket        *string           `json:"ticket,omitempty"`
}

// BriefCaseDayLine is one case asking for something today (`_dossiers`).
type BriefCaseDayLine struct {
	CaseID int64  `json:"case_id"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

// BriefAwaitingLine is one conversation where the owner waits for the others.
type BriefAwaitingLine struct {
	Conversation *int64  `json:"conversation"`
	Title        *string `json:"title"`
	AtLocal      *string `json:"at_local"`
}

// BriefToReadLine is one conversation to read.
type BriefToReadLine struct {
	Conversation *int64  `json:"conversation"`
	Title        *string `json:"title"`
}

// BriefRuleLine is one rule in the brief block (`_regle`).
type BriefRuleLine struct {
	ID     int64   `json:"id"`
	Text   string  `json:"text"`
	ToSort bool    `json:"to_sort,omitempty"`
	EndsAt *string `json:"ends_at,omitempty"`
}

// BriefDayResult is the answer of `brief day` (`vue_jour`): every section read.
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
	Rules                 []BriefRuleLine        `json:"rules"`
	MoreRules             *string                `json:"more_rules,omitempty"`
	InFull                string                 `json:"in_full"`
}

const briefInstruction = "Everything Visum knows is here, as of the collection below: no other list of Visum to run. Open a message only for a precise doubt."
const briefInFull = "(In full, only if asked: `visum to-handle`, `visum to-handle --awaiting-reply`. Before a meeting: `visum brief --meeting ID`.)"

// briefUrgencies is `_urgences` (the parts the ported store reads answer).
func briefUrgencies(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location, tr *core.Translator,
	scope *core.SpaceScope) ([]string, *DeferredQualification, error) {
	lines := []string{}
	sinceRow := ""
	if now, err := core.ParseUTC(nowISO); err == nil {
		sinceRow = core.ToUTCISO(now.AddDate(0, 0, -briefCollectionDays))
	}
	for _, part := range []func() ([]string, error){
		func() ([]string, error) { return briefUncertainSends(ctx, c, sinceRow, scope) },
		func() ([]string, error) { return briefSourceWarnings(ctx, c, sinceRow) },
		func() ([]string, error) { return briefUnsentApprovals(ctx, c, sinceRow, scope) },
		func() ([]string, error) { return briefOwnerWaits(ctx, c) },
	} {
		found, err := part()
		if err != nil {
			return nil, nil, err
		}
		lines = append(lines, found...)
	}
	deferred, err := deferredQualifications(ctx, c, tr)
	if err != nil {
		return nil, nil, err
	}
	if deferred != nil {
		lines = append(lines, fmt.Sprintf("%d qualification(s) put off on sent messages, still to do",
			len(deferred.Contacts)+len(deferred.Subjects)))
	}
	for _, part := range []func() ([]string, error){
		func() ([]string, error) { return briefUnreportedSends(ctx, c) },
		func() ([]string, error) { return briefLateUrgencies(ctx, c, nowISO, loc, scope) },
		func() ([]string, error) { return briefInvitationUrgencies(ctx, c, nowISO, loc, scope) },
	} {
		found, err := part()
		if err != nil {
			return nil, nil, err
		}
		lines = append(lines, found...)
	}
	return lines, deferred, nil
}

// briefUncertainSends names the sends nobody knows the fate of.
func briefUncertainSends(ctx context.Context, c *sql.Conn, sinceRow string, scope *core.SpaceScope) ([]string, error) {
	lines := []string{}
	uncertainRows, err := rowMap(ctx, c,
		"SELECT e.id, e.canal_id, c.titre AS canal FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id "+
			"WHERE e.simule=0 AND e.ref_message IS NULL AND e.http IS NULL AND e.le>? ORDER BY e.id", sinceRow)
	if err != nil {
		return nil, err
	}
	for _, row := range scopedRows(uncertainRows, "canal_id", scope) {
		where := rowString(row, "canal")
		if where == "" {
			where = "-"
		}
		lines = append(lines, fmt.Sprintf("send %d (%s): nobody knows whether it left; look in the conversation, then `visum delivery resolve %d`",
			mustInt(row, "id"), where, mustInt(row, "id")))
	}
	return lines, nil
}

// briefSourceWarnings names the sources no longer read and the suspension of automatic sends.
func briefSourceWarnings(ctx context.Context, c *sql.Conn, sinceRow string) ([]string, error) {
	lines := []string{}
	connectorRows, err := rowMap(ctx, c,
		"SELECT DISTINCT connecteur FROM passe WHERE mode<>'a_sec' AND debut>?", sinceRow) //nolint:misspell // stored pass mode, shared with Python
	if err != nil {
		return nil, err
	}
	for _, connectorRow := range connectorRows {
		connector := rowString(connectorRow, "connecteur")
		passRows, err := rowMap(ctx, c,
			"SELECT erreurs FROM passe WHERE connecteur IS ? AND mode<>'a_sec' ORDER BY id DESC LIMIT ?",
			connector, core.ViewFailingPasses)
		if err != nil {
			return nil, err
		}
		errTexts := make([]string, 0, len(passRows))
		for _, pass := range passRows {
			errTexts = append(errTexts, rowString(pass, "erreurs"))
		}
		if core.IsSourceFailing(errTexts, briefWarningPrefix) {
			lines = append(lines, fmt.Sprintf("%s is not being read any more: what follows may be out of date", connector))
		}
	}
	if setting, ok, err := agendaSettingOnConn(ctx, c, "auto_suspendu"); err == nil && ok && setting == "1" {
		lines = append(lines, "automatic sends are suspended")
	} else if err != nil {
		return nil, err
	}
	return lines, nil
}

// briefUnsentApprovals names the proposals approved and not sent.
func briefUnsentApprovals(ctx context.Context, c *sql.Conn, sinceRow string, scope *core.SpaceScope) ([]string, error) {
	lines := []string{}
	approvedRows, err := rowMap(ctx, c, `
		SELECT p.id, p.canal_id, p.destinataires, c.titre FROM proposition p
		JOIN reponse_titulaire r ON r.id=(SELECT MAX(id) FROM reponse_titulaire WHERE proposition_id=p.id)
		LEFT JOIN canal c ON c.id=p.canal_id
		WHERE p.etat='decidee' AND r.reponse IN ('valide_tel_quel','corrige') AND r.cree_le>?
		  AND NOT EXISTS (SELECT 1 FROM envoi e WHERE e.simule=0
						  AND (e.proposition_id=p.id OR (e.canal_id=p.canal_id AND e.le>=r.cree_le)))
		  AND NOT EXISTS (SELECT 1 FROM message m WHERE m.canal_id=p.canal_id AND m.recu_le>=r.cree_le
						  AND m.emetteur IN ('titulaire','assistant','assistant_presume')) ORDER BY p.id`, sinceRow)
	if err != nil {
		return nil, err
	}
	for _, row := range scopedRows(approvedRows, "canal_id", scope) {
		where := rowString(row, "destinataires")
		if where == "" {
			where = rowString(row, "titre")
		}
		if where == "" {
			where = "-"
		}
		lines = append(lines, fmt.Sprintf("proposal %d (%s): approved, not sent", mustInt(row, "id"), where))
	}
	return lines, nil
}

// briefOwnerWaits names the wake-ups not seen and the mandates waiting for the owner.
func briefOwnerWaits(ctx context.Context, c *sql.Conn) ([]string, error) {
	lines := []string{}
	wakeupRow, err := oneRow(ctx, c,
		"SELECT COUNT(*) AS n, MAX(id) AS last_id FROM reveil WHERE suite IS NULL AND pris_en_compte_le IS NULL "+
			"AND COALESCE(detail,'')<>'ombre'") //nolint:misspell // stored wakeup shadow mark, shared with Python
	if err != nil {
		return nil, err
	}
	if wakeupRow != nil {
		if n, _ := mapInt(wakeupRow, "n"); n > 0 {
			last, _ := mapInt(wakeupRow, "last_id")
			lines = append(lines, fmt.Sprintf("%d wake-up(s) not seen, the last: `visum wakeup show %d`", n, last))
		}
	}
	mandateRows, err := rowMap(ctx, c, "SELECT id, titre FROM mandat WHERE etat='propose' ORDER BY id")
	if err != nil {
		return nil, err
	}
	for _, row := range mandateRows {
		lines = append(lines, fmt.Sprintf("mandate %d waits for the owner: %s", mustInt(row, "id"), rowString(row, "titre")))
	}
	return lines, nil
}

// briefUnreportedSends counts the automatic sends still to report.
func briefUnreportedSends(ctx context.Context, c *sql.Conn) ([]string, error) {
	lines := []string{}
	unreportedRow, err := oneRow(ctx, c, `
		SELECT COUNT(*) AS n FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id
		WHERE e.mode='auto' AND e.simule=0 AND e.type='message' AND COALESCE(c.type,'')<>'notes' AND NOT EXISTS
		  (SELECT 1 FROM lien l WHERE l.objet_table='envoi' AND l.objet_id=e.id AND l.type='compte_rendu')`)
	if err != nil {
		return nil, err
	}
	if unreportedRow != nil {
		if n, _ := mapInt(unreportedRow, "n"); n > 0 {
			lines = append(lines, fmt.Sprintf("%d automatic send(s) to report to the owner", n))
		}
	}
	return lines, nil
}

// briefLateUrgencies names the late answers.
func briefLateUrgencies(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location, scope *core.SpaceScope) ([]string, error) {
	lines := []string{}
	late, err := briefLateReplies(ctx, c, nowISO, loc, scope)
	if err != nil {
		return nil, err
	}
	for _, item := range late[:min(core.ViewShortList, len(late))] {
		lines = append(lines, fmt.Sprintf("message %d, the answer is late: %s", item.id, item.title))
	}
	if len(late) > core.ViewShortList {
		lines = append(lines, fmt.Sprintf("and %d more late answers", len(late)-core.ViewShortList))
	}
	return lines, nil
}

// briefInvitationUrgencies names the invitations without an answer.
func briefInvitationUrgencies(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location, scope *core.SpaceScope) ([]string, error) {
	lines := []string{}
	_, farEnd, err := core.DaysWindow(nowISO, 3650, 0, loc)
	if err != nil {
		return nil, err
	}
	events, err := agendaEventsQuery(ctx, c, nowISO, farEnd, nowISO, false, loc)
	if err != nil {
		return nil, err
	}
	decisions, err := agendaDecisionsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	invitations := []core.AgendaEvent{}
	for _, ev := range agendaPendingEvents(scopedEvents(events, scope)) {
		decision := core.CurrentAgendaDecision(ev, decisions)
		if decision != nil && containsString(core.AgendaDecisionsWithoutReply, decision.Decision) {
			continue
		}
		invitations = append(invitations, ev)
	}
	for _, ev := range invitations[:min(core.ViewShortList, len(invitations))] {
		subject := "-"
		if ev.Subject != nil && *ev.Subject != "" {
			subject = *ev.Subject
		}
		local := ""
		if ev.StartISO != "" {
			if parsed, perr := core.ParseUTC(ev.StartISO); perr == nil {
				local = briefShortLocal(core.LocalISO(parsed, loc))
			}
		}
		lines = append(lines, fmt.Sprintf("invitation without an answer: %s, %s (meeting %d)", subject, local, ev.ID))
	}
	if len(invitations) > core.ViewShortList {
		lines = append(lines, fmt.Sprintf("and %d more invitations without an answer", len(invitations)-core.ViewShortList))
	}
	return lines, nil
}

// BriefDay is `brief day` (`vue_jour`): the collection, urgency, agenda, draft and rule sections
// on one read connection; the triage sections (open points, cases, follow-ups, closed without a
// reply, awaiting, to read, onboarding) from the shared triage list and the conversations view.
func (d *DB) BriefDay(ctx context.Context, nowISO string, loc *time.Location, tr *core.Translator) (BriefDayResult, error) {
	return d.BriefDayIn(ctx, nowISO, loc, tr, nil)
}

// BriefDayIn is BriefDay cut to a space (`--space`): what hangs on a conversation or an event of another space is
// left out; the collection, the wake-ups, the mandates and the qualifications put off belong to no space.
func (d *DB) BriefDayIn(ctx context.Context, nowISO string, loc *time.Location, tr *core.Translator,
	scope *core.SpaceScope) (BriefDayResult, error) {
	result := BriefDayResult{
		View: "today", Instruction: briefInstruction, NowLocal: localPtr(nowISO, loc),
		LastCollected: []BriefSourceLine{}, Urgencies: []string{}, Agenda: []BriefAgendaLine{},
		OpenPoints: []BriefPointLine{}, Drafts: []BriefDraftLine{}, Rules: []BriefRuleLine{}, InFull: briefInFull,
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
		for _, row := range passRows {
			result.LastCollected = append(result.LastCollected, BriefSourceLine{
				Connector: rowString(row, "connecteur"), AtLocal: localPtr(rowString(row, "fin"), loc),
			})
		}
		urgencies, deferred, err := briefUrgencies(ctx, c, nowISO, loc, tr, scope)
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
		draftRows, err := rowMap(ctx, c,
			"SELECT p.id, p.canal_id, p.destinataires, c.titre FROM proposition p LEFT JOIN canal c ON c.id=p.canal_id "+
				"WHERE p.etat='ouverte' AND p.action='propose' ORDER BY p.id DESC")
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

// briefDayTriage fills the triage-built sections of the day view (`vue_conversations` over the
// shared list, the cases of `_dossiers`, the awaiting view and the onboarding block).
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

// --- collection coverage and calendar anchor (shared by the exchanges, search and agenda reads) ---

// CoverageFilters are the space, category, account and tool cuts of a filtered reading.
type CoverageFilters struct {
	Space    *string
	Category *string
	Account  *string
	Tool     *string
}

// CoverageAccountLine is one flagged account of the coverage block.
type CoverageAccountLine struct {
	Account           string
	Provider          string
	CoveredSinceLocal *string
}

// CollectionCoverageBlock is the `couverture` block: the flagged accounts and its warning sentence.
type CollectionCoverageBlock struct {
	Accounts []CoverageAccountLine
	Warning  string
}

// coverageRecentDays is how recent a coverage counts without a since bound (`COUVERTURE_RECENTE_J`).
const coverageRecentDays = 90

func coverageFold(value *string) string {
	if value == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(*value))
}

// CollectionCoverage is `bloc_couverture`: the accounts whose local coverage may be incomplete for
// the reading, or nil when none is flagged.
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

// coverageAccountRows is `couverture_comptes`: the oldest stored message per active account, or per
// system for the channels without an account when no account row stands and no account cut was asked.
func coverageAccountRows(ctx context.Context, c *sql.Conn, filters CoverageFilters) ([]map[string]any, error) {
	where := []string{"cp.actif=1"}
	params := []any{}
	if folded := coverageFold(filters.Space); folded != "" {
		where = append(where, "(lower(e.slug)=? OR lower(e.nom)=?)")
		params = append(params, folded, folded)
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
	rows, err := rowMap(ctx, c, "SELECT cp.slug AS compte, cp.provider, MIN(m.recu_le) AS couvert_depuis "+
		"FROM compte cp LEFT JOIN espace e ON e.id=cp.espace_id LEFT JOIN canal c ON c.compte_id=cp.id"+toolJoin+
		" LEFT JOIN message m ON m.canal_id=c.id WHERE "+strings.Join(where, " AND ")+" GROUP BY cp.id ORDER BY cp.id", params...)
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
	return rowMap(ctx, c, "SELECT c.systeme AS compte, c.systeme AS provider, MIN(m.recu_le) AS couvert_depuis "+
		"FROM canal c LEFT JOIN message m ON m.canal_id=c.id WHERE "+strings.Join(whereC, " AND ")+" GROUP BY c.systeme ORDER BY c.systeme", paramsC...)
}

// AgendaAnchorWarning is `_avertir_couverture`: the calendar was never read, or was last read more
// than six hours ago, as a warning sentence; "" when the anchor is fresh.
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
