// The day view of `brief` (ported from `vue_jour` of `assistant/services_vues.py`): what is left to
// do today — last collection, urgencies, today's meetings, waiting drafts, deferred qualifications and
// the rules for resuming. Reading only, and it neither scores nor sorts by importance: what is left
// out is counted, with the notice that says so. The open-points sections of the reference (triage
// conversations, cases, follow-ups) belong to the triage store unit and are not recomputed here.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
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

// BriefDeferredQualification counts the qualifications put off, by kind.
type BriefDeferredQualification struct {
	Contacts int `json:"contacts"`
	Topics   int `json:"topics"`
}

// BriefRuleLine is one rule in the brief block (`_regle`).
type BriefRuleLine struct {
	ID     int64   `json:"id"`
	Text   string  `json:"text"`
	ToSort bool    `json:"to_sort,omitempty"`
	EndsAt *string `json:"ends_at,omitempty"`
}

// BriefDayResult is the answer of `brief day` (`vue_jour`), agenda and urgencies complete, the
// triage-driven sections awaiting their store unit.
type BriefDayResult struct {
	View                  string                      `json:"view"`
	Instruction           string                      `json:"instruction"`
	NowLocal              *string                     `json:"now"`
	LastCollected         []BriefSourceLine           `json:"last_collected"`
	Urgencies             []string                    `json:"urgencies"`
	MoreUrgencies         *string                     `json:"more_urgencies,omitempty"`
	Agenda                []BriefAgendaLine           `json:"agenda"`
	MoreMeetings          *string                     `json:"more_meetings,omitempty"`
	Drafts                []BriefDraftLine            `json:"drafts"`
	MoreDrafts            *string                     `json:"more_drafts,omitempty"`
	DeferredQualification *BriefDeferredQualification `json:"deferred_qualification,omitempty"`
	Rules                 []BriefRuleLine             `json:"rules"`
	MoreRules             *string                     `json:"more_rules,omitempty"`
	InFull                string                      `json:"in_full"`
}

const briefInstruction = "Everything Visum knows is here, as of the collection below: no other list of Visum to run. Open a message only for a precise doubt."
const briefInFull = "(In full, only if asked: `visum to-handle`, `visum to-handle --awaiting-reply`. Before a meeting: `visum brief --meeting ID`.)"

func briefMore(n int) *string {
	text := fmt.Sprintf("and %d more", n)
	return &text
}

// briefShortLocal renders a local ISO time as `11/12 09:30` (`_court`).
func briefShortLocal(local string) string {
	if len(local) < 16 {
		return "-"
	}
	return local[8:10] + "/" + local[5:7] + " " + local[11:16]
}

// briefDecisionLineOf is `_decision`.
func briefDecisionLineOf(decision *core.AgendaDecision) *BriefDecisionLine {
	if decision == nil {
		return nil
	}
	return &BriefDecisionLine{
		Decision: decision.Decision, Label: core.AgendaDecisionLabel(decision.Decision),
		Source: decision.Source, Reason: decision.Reason,
	}
}

// briefRulesFor loads the rules and picks those a moment shows (`_regles`): at most ViewRulesShown,
// the rest counted.
func briefRulesFor(ctx context.Context, c *sql.Conn, moment string, targetSet core.RuleTargetSet, nowISO string, loc *time.Location) ([]BriefRuleLine, *string, error) {
	loaded, err := loadRulesOnConn(ctx, c)
	if err != nil {
		return nil, nil, err
	}
	rules := storedRulesOf(loaded)
	shown, _ := core.RulesToShow(rules, []string{moment}, targetSet, nowISO, len(rules))
	shownRules := make([]core.StoredRule, 0, len(shown))
	for _, pair := range shown {
		shownRules = append(shownRules, pair.Rule)
	}
	cut, left := core.CutList(shownRules, core.ViewRulesShown)
	out := []BriefRuleLine{}
	byID := loadedRulesByID(loaded)
	for _, rule := range cut {
		line := BriefRuleLine{ID: rule.ID, Text: rule.Text, ToSort: rule.ToSort}
		if entry, ok := byID[rule.ID]; ok {
			line.EndsAt = localPtr(entry.rule.EndsAt, loc)
		}
		out = append(out, line)
	}
	var more *string
	if left > 0 {
		more = briefMore(left)
	}
	return out, more, nil
}

func briefListCut[T any](items []T, maximum int) ([]T, *string) {
	cut, left := core.CutList(items, maximum)
	var more *string
	if left > 0 {
		more = briefMore(left)
	}
	return cut, more
}

// briefAgendaOfDay is today's meetings, cancelled included (`_agenda`).
func briefAgendaOfDay(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location) ([]BriefAgendaLine, error) {
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, err
	}
	day := core.LocalDay(now, loc)
	_, endISO, err := core.DatesWindow(day, day, loc)
	if err != nil {
		return nil, err
	}
	events, err := agendaEventsQuery(ctx, c, nowISO, endISO, nowISO, true, loc)
	if err != nil {
		return nil, err
	}
	decisions, err := agendaDecisionsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	linked, err := agendaLinkedPairsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	standingDecision := map[int64]*core.AgendaDecision{}
	counted := []core.AgendaEvent{}
	for _, ev := range events {
		decision := core.CurrentAgendaDecision(ev, decisions)
		standingDecision[ev.ID] = decision
		if !core.DecisionWithoutOwner(decision) {
			counted = append(counted, ev)
		}
	}
	pairs, err := core.FindConflicts(counted, linked, loc)
	if err != nil {
		return nil, err
	}
	conflictsWith := map[int64][]int64{}
	for _, pair := range pairs {
		conflictsWith[pair.A.ID] = append(conflictsWith[pair.A.ID], pair.B.ID)
		conflictsWith[pair.B.ID] = append(conflictsWith[pair.B.ID], pair.A.ID)
	}
	out := []BriefAgendaLine{}
	for _, ev := range events {
		line := BriefAgendaLine{
			ID: ev.ID, StartLocal: localPtr(ev.StartISO, loc), EndLocal: localPtr(ev.EndISO, loc),
			Subject: ev.Subject, Organizer: ev.OrganizerName, AllDay: ev.AllDay, Cancelled: ev.Cancelled,
		}
		if ev.Block {
			block := true
			line.Block = &block
		}
		if decision := briefDecisionLineOf(standingDecision[ev.ID]); decision != nil {
			line.Decision = decision
		}
		if others, ok := conflictsWith[ev.ID]; ok {
			line.ConflictsWith = others
		}
		out = append(out, line)
	}
	return out, nil
}

// briefReplyLateDays is the reply-late delay of the settings (`reply_late_days`, default 2).
func briefReplyLateDays(ctx context.Context, c *sql.Conn) int {
	value, ok, err := agendaSettingOnConn(ctx, c, "reply_late_days")
	if err != nil || !ok {
		return 2
	}
	days, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || days < 0 {
		return 2
	}
	return days
}

type briefLateMessage struct {
	id       int64
	deadline string
	title    string
}

// briefLateReplies is `_relances` reduced to its lines: waiting messages whose follow-up deadline
// has passed, earliest deadline first.
func briefLateReplies(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location) ([]briefLateMessage, error) {
	rows, err := rowMap(ctx, c,
		"SELECT m.id, m.objet, m.auteur_nom, m.statut, m.recu_le, m.echeance_relance, "+
			"d.ne_jamais_relancer AS ne_jamais_relancer, d.etat AS dossier_etat "+
			"FROM message m LEFT JOIN dossier d ON d.id=m.dossier_id "+
			"WHERE m.statut IN ('a_repondre','propose','envoye')") //nolint:misspell // stored message statuses, shared with Python
	if err != nil {
		return nil, err
	}
	delayDays := briefReplyLateDays(ctx, c)
	out := []briefLateMessage{}
	for _, row := range rows {
		if mustInt(row, "ne_jamais_relancer") != 0 {
			continue
		}
		if state := rowString(row, "dossier_etat"); state == "clos" || state == "abandonne" { //nolint:misspell // stored case states, shared with Python
			continue
		}
		deadline := rowString(row, "echeance_relance")
		if deadline == "" {
			received := rowString(row, "recu_le")
			if received == "" {
				received = nowISO
			}
			computed, err := core.AddWorkingDays(received, delayDays, loc, nil)
			if err != nil {
				continue
			}
			deadline = computed
		}
		if deadline > nowISO {
			continue
		}
		title := rowString(row, "objet")
		if title == "" {
			title = rowString(row, "auteur_nom")
		}
		out = append(out, briefLateMessage{id: mustInt(row, "id"), deadline: deadline, title: core.FirstWords(title, 12)})
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].deadline < out[j-1].deadline; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

// briefUrgencies is `_urgences` (the parts the ported store reads answer).
func briefUrgencies(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location) ([]string, *BriefDeferredQualification, error) {
	lines := []string{}
	sinceRow := ""
	if now, err := core.ParseUTC(nowISO); err == nil {
		sinceRow = core.ToUTCISO(now.AddDate(0, 0, -briefCollectionDays))
	}
	uncertainRows, err := rowMap(ctx, c,
		"SELECT e.id, c.titre AS canal FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id "+
			"WHERE e.simule=0 AND e.ref_message IS NULL AND e.http IS NULL AND e.le>? ORDER BY e.id", sinceRow)
	if err != nil {
		return nil, nil, err
	}
	for _, row := range uncertainRows {
		where := rowString(row, "canal")
		if where == "" {
			where = "-"
		}
		lines = append(lines, fmt.Sprintf("send %d (%s): nobody knows whether it left; look in the conversation, then `visum delivery resolve %d`",
			mustInt(row, "id"), where, mustInt(row, "id")))
	}
	connectorRows, err := rowMap(ctx, c,
		"SELECT DISTINCT connecteur FROM passe WHERE mode<>'a_sec' AND debut>?", sinceRow) //nolint:misspell // stored pass mode, shared with Python
	if err != nil {
		return nil, nil, err
	}
	for _, connectorRow := range connectorRows {
		connector := rowString(connectorRow, "connecteur")
		passRows, err := rowMap(ctx, c,
			"SELECT erreurs FROM passe WHERE connecteur IS ? AND mode<>'a_sec' ORDER BY id DESC LIMIT ?",
			connector, core.ViewFailingPasses)
		if err != nil {
			return nil, nil, err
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
		return nil, nil, err
	}
	approvedRows, err := rowMap(ctx, c, `
		SELECT p.id, p.destinataires, c.titre FROM proposition p
		JOIN reponse_titulaire r ON r.id=(SELECT MAX(id) FROM reponse_titulaire WHERE proposition_id=p.id)
		LEFT JOIN canal c ON c.id=p.canal_id
		WHERE p.etat='decidee' AND r.reponse IN ('valide_tel_quel','corrige') AND r.cree_le>?
		  AND NOT EXISTS (SELECT 1 FROM envoi e WHERE e.simule=0
						  AND (e.proposition_id=p.id OR (e.canal_id=p.canal_id AND e.le>=r.cree_le)))
		  AND NOT EXISTS (SELECT 1 FROM message m WHERE m.canal_id=p.canal_id AND m.recu_le>=r.cree_le
						  AND m.emetteur IN ('titulaire','assistant','assistant_presume')) ORDER BY p.id`, sinceRow)
	if err != nil {
		return nil, nil, err
	}
	for _, row := range approvedRows {
		where := rowString(row, "destinataires")
		if where == "" {
			where = rowString(row, "titre")
		}
		if where == "" {
			where = "-"
		}
		lines = append(lines, fmt.Sprintf("proposal %d (%s): approved, not sent", mustInt(row, "id"), where))
	}
	wakeupRow, err := oneRow(ctx, c,
		"SELECT COUNT(*) AS n, MAX(id) AS last_id FROM reveil WHERE suite IS NULL AND pris_en_compte_le IS NULL "+
			"AND COALESCE(detail,'')<>'ombre'") //nolint:misspell // stored wakeup shadow mark, shared with Python
	if err != nil {
		return nil, nil, err
	}
	if wakeupRow != nil {
		if n, _ := mapInt(wakeupRow, "n"); n > 0 {
			last, _ := mapInt(wakeupRow, "last_id")
			lines = append(lines, fmt.Sprintf("%d wake-up(s) not seen, the last: `visum wakeup show %d`", n, last))
		}
	}
	mandateRows, err := rowMap(ctx, c, "SELECT id, titre FROM mandat WHERE etat='propose' ORDER BY id")
	if err != nil {
		return nil, nil, err
	}
	for _, row := range mandateRows {
		lines = append(lines, fmt.Sprintf("mandate %d waits for the owner: %s", mustInt(row, "id"), rowString(row, "titre")))
	}
	deferred := &BriefDeferredQualification{}
	debtRows, err := rowMap(ctx, c,
		"SELECT type, COUNT(*) AS n FROM qualification_differee WHERE envoi_id IS NOT NULL AND levee_le IS NULL GROUP BY type")
	if err != nil {
		return nil, nil, err
	}
	for _, row := range debtRows {
		n, _ := mapInt(row, "n")
		switch rowString(row, "type") {
		case "personne": //nolint:misspell // stored debt kind, shared with Python
			deferred.Contacts += int(n)
		case "sujet": //nolint:misspell // stored debt kind, shared with Python
			deferred.Topics += int(n)
		default:
		}
	}
	if deferred.Contacts+deferred.Topics > 0 {
		lines = append(lines, fmt.Sprintf("%d qualification(s) put off on sent messages, still to do",
			deferred.Contacts+deferred.Topics))
	} else {
		deferred = nil
	}
	unreportedRow, err := oneRow(ctx, c, `
		SELECT COUNT(*) AS n FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id
		WHERE e.mode='auto' AND e.simule=0 AND e.type='message' AND COALESCE(c.type,'')<>'notes' AND NOT EXISTS
		  (SELECT 1 FROM lien l WHERE l.objet_table='envoi' AND l.objet_id=e.id AND l.type='compte_rendu')`)
	if err != nil {
		return nil, nil, err
	}
	if unreportedRow != nil {
		if n, _ := mapInt(unreportedRow, "n"); n > 0 {
			lines = append(lines, fmt.Sprintf("%d automatic send(s) to report to the owner", n))
		}
	}
	late, err := briefLateReplies(ctx, c, nowISO, loc)
	if err != nil {
		return nil, nil, err
	}
	for _, item := range late[:min(core.ViewShortList, len(late))] {
		lines = append(lines, fmt.Sprintf("message %d, the answer is late: %s", item.id, item.title))
	}
	if len(late) > core.ViewShortList {
		lines = append(lines, fmt.Sprintf("and %d more late answers", len(late)-core.ViewShortList))
	}
	_, farEnd, err := core.DaysWindow(nowISO, 3650, 0, loc)
	if err != nil {
		return nil, nil, err
	}
	events, err := agendaEventsQuery(ctx, c, nowISO, farEnd, nowISO, false, loc)
	if err != nil {
		return nil, nil, err
	}
	decisions, err := agendaDecisionsOnConn(ctx, c)
	if err != nil {
		return nil, nil, err
	}
	invitations := []core.AgendaEvent{}
	for _, ev := range agendaPendingEvents(events) {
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
	return lines, deferred, nil
}

// BriefDay is `brief day` (`vue_jour`): the agenda and urgency sections are read from the local store;
// the triage-built sections await the triage store unit (see the file header).
func (d *DB) BriefDay(ctx context.Context, nowISO string, loc *time.Location) (BriefDayResult, error) {
	result := BriefDayResult{
		View: "today", Instruction: briefInstruction, NowLocal: localPtr(nowISO, loc),
		LastCollected: []BriefSourceLine{}, Urgencies: []string{}, Agenda: []BriefAgendaLine{},
		Drafts: []BriefDraftLine{}, Rules: []BriefRuleLine{}, InFull: briefInFull,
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
		urgencies, deferred, err := briefUrgencies(ctx, c, nowISO, loc)
		if err != nil {
			return err
		}
		result.Urgencies, result.MoreUrgencies = briefListCut(urgencies, core.ViewUrgencies)
		result.DeferredQualification = deferred
		agenda, err := briefAgendaOfDay(ctx, c, nowISO, loc)
		if err != nil {
			return err
		}
		result.Agenda, result.MoreMeetings = briefListCut(agenda, core.ViewMeetingsOfDay)
		draftRows, err := rowMap(ctx, c,
			"SELECT p.id, p.destinataires, c.titre FROM proposition p LEFT JOIN canal c ON c.id=p.canal_id "+
				"WHERE p.etat='ouverte' AND p.action='propose' ORDER BY p.id DESC")
		if err != nil {
			return err
		}
		drafts := []BriefDraftLine{}
		for _, row := range draftRows {
			where := textPtr(row, "destinataires")
			if where == nil {
				where = textPtr(row, "titre")
			}
			drafts = append(drafts, BriefDraftLine{Proposal: mustInt(row, "id"), Recipients: where})
		}
		result.Drafts, result.MoreDrafts = briefListCut(drafts, core.ViewShortList)
		rules, moreRules, err := briefRulesFor(ctx, c, "resuming", core.RuleTargetSet{}, nowISO, loc)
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
	return result, nil
}
