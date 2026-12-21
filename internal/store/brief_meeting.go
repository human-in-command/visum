// The meeting view of `brief` (ported from `vue_reunion` of `assistant/services_vues.py`): what to
// have in mind for a meeting — the event, its people, their recent exchanges, what is open with them
// (from the shared triage list) and their open cases, and the rules for the meeting. Reading only.
// This file also carries the helpers shared by the two brief views (rules shown, list cuts, late
// replies, the day points and cases).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// BriefMeetingDecisionLine is the standing decision of the meeting event (`_resume_decision`).
type BriefMeetingDecisionLine struct {
	ID         int64   `json:"id"`
	Decision   string  `json:"decision"`
	Label      string  `json:"label"`
	Source     string  `json:"source"`
	Reason     *string `json:"reason"`
	SinceLocal *string `json:"since_local"`
	Scope      string  `json:"scope"`
}

// BriefMeetingEventLine is the event of the meeting view.
type BriefMeetingEventLine struct {
	ID          int64                     `json:"id"`
	Subject     *string                   `json:"subject"`
	StartLocal  *string                   `json:"start_local"`
	EndLocal    *string                   `json:"end_local"`
	Cancelled   bool                      `json:"cancelled"`
	Organizer   *string                   `json:"organizer"`
	OwnerAnswer *string                   `json:"owner_answer"`
	Decision    *BriefMeetingDecisionLine `json:"decision"`
}

// BriefAttendeeLine is one person at the meeting.
type BriefAttendeeLine struct {
	Name   string  `json:"name"`
	Answer *string `json:"answer,omitempty"`
	Role   *string `json:"role,omitempty"`
}

// BriefMessageLine is one exchange shown in the meeting view (`_message`).
type BriefMessageLine struct {
	ID      int64  `json:"id"`
	Author  string `json:"author"`
	AtLocal string `json:"at_local"`
	Excerpt string `json:"excerpt"`
}

// BriefCaseRef is one open case of a person.
type BriefCaseRef struct {
	ID    int64   `json:"id"`
	Title *string `json:"title"`
}

// BriefPersonLine is one person of the meeting with what is open or recent with them.
type BriefPersonLine struct {
	ID           int64              `json:"id"`
	Name         string             `json:"name"`
	Slug         string             `json:"slug"`
	Exchanges    []BriefMessageLine `json:"exchanges,omitempty"`
	OpenMessages []int64            `json:"open_messages,omitempty"`
	Cases        []BriefCaseRef     `json:"cases,omitempty"`
}

// BriefMeetingResult is the answer of `brief meeting` (`vue_reunion`).
type BriefMeetingResult struct {
	View          string                `json:"view"`
	Event         BriefMeetingEventLine `json:"event"`
	Attendees     []BriefAttendeeLine   `json:"attendees"`
	MoreAttendees *string               `json:"more_attendees,omitempty"`
	NoExchanges   *string               `json:"no_exchanges,omitempty"`
	People        []BriefPersonLine     `json:"people,omitempty"`
	MorePeople    *string               `json:"more_people,omitempty"`
	Rules         []BriefRuleLine       `json:"rules"`
	MoreRules     *string               `json:"more_rules,omitempty"`
}

const briefNoSpaceText = "the space of this meeting is not known: no exchange is shown"

// briefAuthorLabel is `auteur_affiche`: “[agent]” for an agent, the owner label for the owner's own.
func briefAuthorLabel(row map[string]any, tr *core.Translator) string {
	sender := rowString(row, "emetteur")
	if containsString(core.AgentSenders, sender) {
		return "[agent]"
	}
	if sender == "titulaire" || sender == "" && mustInt(row, "de_titulaire") != 0 { //nolint:misspell // stored sender value, shared with Python
		return ruleTranslator(tr).T("msg.emetteur.owner_label")
	}
	author := rowString(row, "auteur_nom")
	if author == "" {
		author = rowString(row, "auteur_mail")
	}
	return author
}

// briefPersonCasesSQL is the open cases of one person of the meeting view, sealed-only cases hidden (#695). Pure SQL text.
func briefPersonCasesSQL() string {
	return "SELECT d.id, d.titre FROM dossier d JOIN dossier_personne x ON x.dossier_id=d.id WHERE x.personne_id=? " +
		"AND d.etat IN ('ouvert','attente_titulaire','attente_tiers') AND " + unsealedCaseCondition("d") + " ORDER BY d.id DESC LIMIT ?" //nolint:misspell // stored case states, shared with Python
}

// briefMessageLineOf renders one message for the brief (`_message`) with the default word cap.
func briefMessageLineOf(ctx context.Context, c *sql.Conn, row map[string]any, channelType string, loc *time.Location, tr *core.Translator) (BriefMessageLine, error) {
	return briefMessageLine(ctx, c, row, channelType, 0, nil, loc, tr)
}

func briefExchangesOf(ctx context.Context, c *sql.Conn, personID int64, nature string, spaceID *int64, closePerson bool, sinceISO string, seen map[int64]bool, loc *time.Location, tr *core.Translator) ([]BriefMessageLine, error) {
	candidates, err := exchangeSelection(ctx, c, personID, nature, spaceID, &sinceISO, nil, nil)
	if err != nil {
		return nil, err
	}
	if len(candidates) > 200 {
		candidates = candidates[len(candidates)-200:]
	}
	messages := make([]core.MeetingMessage, 0, len(candidates))
	for _, candidate := range candidates {
		messages = append(messages, core.MeetingMessage{
			ID: candidate.ID, ReceivedAt: candidate.ReceivedAt,
			FromOwner: candidate.FromOwner, Direct: candidate.ChannelType == "chat_1a1",
		})
	}
	kept := core.LatestMeetingMessages(messages, closePerson, sinceISO, seen)
	for _, item := range kept {
		seen[item.ID] = true
	}
	out := []BriefMessageLine{}
	for _, item := range kept {
		row, err := oneRow(ctx, c, readableMessageByIDSQL(), item.ID)
		if err != nil {
			return nil, err
		}
		if row == nil {
			continue
		}
		line, err := briefMessageLineOf(ctx, c, row, "", loc, tr)
		if err != nil {
			return nil, err
		}
		out = append(out, line)
	}
	return out, nil
}

func briefMeetingPeople(ctx context.Context, c *sql.Conn, ev core.AgendaEvent, attendees []core.AgendaAttendee, nowISO string, loc *time.Location, tr *core.Translator, ouverts map[int64][]int64) ([]BriefPersonLine, *string, error) {
	presentIDs := []int64{}
	var organizerID *int64
	for _, attendee := range attendees {
		if attendee.PersonID != nil {
			presentIDs = append(presentIDs, *attendee.PersonID)
			if attendee.Role == "organizer" || attendee.Role == "organisateur" { //nolint:misspell // stored participant role, shared with Python
				id := *attendee.PersonID
				organizerID = &id
			}
		}
	}
	openSet := map[int64]bool{}
	for personID := range ouverts {
		openSet[personID] = true
	}
	ordered := core.OrderAttendees(presentIDs, organizerID, openSet)
	seen := map[int64]bool{}
	people := []BriefPersonLine{}
	leftPeople := 0
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, nil, err
	}
	for _, personID := range ordered {
		if len(people) >= core.ViewPeopleShown {
			leftPeople++
			continue
		}
		row, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", personID)
		if err != nil {
			return nil, nil, err
		}
		if row == nil {
			continue
		}
		closePerson := organizerID != nil && personID == *organizerID || len(attendees) == 1
		daysBack := core.ViewOtherDays
		if closePerson {
			daysBack = core.ViewNearDays
		}
		sinceISO := core.ToUTCISO(now.AddDate(0, 0, -daysBack))
		exchanges, err := briefExchangesOf(ctx, c, personID, rowString(row, "nature"), ev.SpaceID, closePerson, sinceISO, seen, loc, tr)
		if err != nil {
			return nil, nil, err
		}
		caseRows, err := rowMap(ctx, c, "SELECT d.id, d.titre FROM dossier d JOIN dossier_personne x ON x.dossier_id=d.id WHERE x.personne_id=? AND d.etat IN ('ouvert','attente_titulaire','attente_tiers') AND "+unsealedCaseCondition("d")+" ORDER BY d.id DESC LIMIT ?", personID, core.ViewShortList) //nolint:misspell // stored case states, shared with Python
		if err != nil {
			return nil, nil, err
		}
		line := BriefPersonLine{ID: personID, Name: rowString(row, "nom"), Slug: rowString(row, "slug")}
		if len(exchanges) > 0 {
			line.Exchanges = exchanges
		}
		if open, ok := ouverts[personID]; ok && len(open) > 0 {
			line.OpenMessages = open
		}
		for _, caseRow := range caseRows {
			line.Cases = append(line.Cases, BriefCaseRef{ID: mustInt(caseRow, "id"), Title: textPtr(caseRow, "titre")})
		}
		people = append(people, line)
	}
	var more *string
	if leftPeople > 0 {
		more = briefMore(tr, leftPeople)
	}
	return people, more, nil
}

// briefMeetingDecisionOf renders the standing decision of the meeting event (`_resume_decision`).
func briefMeetingDecisionOf(decision *core.AgendaDecision, loc *time.Location) *BriefMeetingDecisionLine {
	if decision == nil {
		return nil
	}
	return &BriefMeetingDecisionLine{ID: decision.ID, Decision: decision.Decision, Label: core.AgendaDecisionLabel(decision.Decision),
		Source: decision.Source, Reason: decision.Reason, SinceLocal: localPtr(decision.ValidFrom, loc), Scope: decisionScopeOf(*decision)}
}

// BriefMeeting is `brief meeting` (`vue_reunion`) for the event a reference names.
func (d *DB) BriefMeeting(ctx context.Context, ref string, nowISO string, loc *time.Location, tr *core.Translator) (BriefMeetingResult, error) {
	result := BriefMeetingResult{View: "meeting", Attendees: []BriefAttendeeLine{}, Rules: []BriefRuleLine{}}
	pairs, err := d.TriageList(ctx, TriageOptions{})
	if err != nil {
		return BriefMeetingResult{}, err
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		ev, err := agendaEventByRefOnConn(ctx, c, ref)
		if err != nil {
			return err
		}
		if ev == nil {
			return agendaEventNotFound(ref)
		}
		decisions, err := agendaDecisionsOnConn(ctx, c)
		if err != nil {
			return err
		}
		result.Event = BriefMeetingEventLine{
			ID: ev.ID, Subject: ev.Subject, StartLocal: localPtr(ev.StartISO, loc),
			EndLocal: localPtr(ev.EndISO, loc), Cancelled: ev.Cancelled, Organizer: ev.OrganizerName,
			OwnerAnswer: ev.OwnerAnswer,
			Decision:    briefMeetingDecisionOf(core.CurrentAgendaDecision(*ev, decisions), loc),
		}
		infos, err := newAgendaPeopleInfo(ctx, c)
		if err != nil {
			return err
		}
		attendees, err := agendaAttendees(ctx, c, *ev, infos)
		if err != nil {
			return err
		}
		others := []core.AgendaAttendee{}
		for _, attendee := range attendees {
			if !attendee.IsOwner {
				others = append(others, attendee)
			}
		}
		shownAttendees, leftAttendees := core.CutList(others, core.ViewAttendeesShown)
		for _, attendee := range shownAttendees {
			line := BriefAttendeeLine{Name: attendee.Name, Answer: attendee.Answer}
			role := attendee.Role
			if role == "organizer" {
				role = "organisateur" //nolint:misspell // stored participant role, shared with Python
			}
			if role != "" && role != "required" && role != "requis" { //nolint:misspell // stored participant role, shared with Python
				line.Role = &role
			}
			result.Attendees = append(result.Attendees, line)
		}
		if leftAttendees > 0 {
			result.MoreAttendees = briefMore(tr, leftAttendees)
		}
		spaceRow, err := oneRow(ctx, c, "SELECT COUNT(*) AS n FROM espace WHERE actif=1")
		if err != nil {
			return err
		}
		activeSpaces := 0
		if spaceRow != nil {
			if n, ok := mapInt(spaceRow, "n"); ok {
				activeSpaces = int(n)
			}
		}
		if ev.SpaceID == nil && activeSpaces > 1 {
			text := briefNoSpaceText
			result.NoExchanges = &text
		} else {
			ouverts, err := briefOpenWithThem(ctx, c, *ev, others, pairs)
			if err != nil {
				return err
			}
			people, morePeople, err := briefMeetingPeople(ctx, c, *ev, others, nowISO, loc, tr, ouverts)
			if err != nil {
				return err
			}
			result.People = people
			result.MorePeople = morePeople
		}
		targetSet := core.RuleTargetSet{}
		for _, attendee := range others {
			if attendee.PersonID != nil {
				targetSet.Person = append(targetSet.Person, *attendee.PersonID)
			}
		}
		if ev.SpaceID != nil {
			targetSet.Space = []int64{*ev.SpaceID}
		}
		rules, moreRules, err := briefRulesFor(ctx, c, "meeting", targetSet, nowISO, loc, tr)
		if err != nil {
			return err
		}
		result.Rules = rules
		result.MoreRules = moreRules
		return nil
	})
	if err != nil {
		return BriefMeetingResult{}, err
	}
	return result, nil
}

// briefOpenWithThem is the « open with them » mapping of `vue_reunion`, from the shared triage list.
func briefOpenWithThem(ctx context.Context, c *sql.Conn, ev core.AgendaEvent, attendees []core.AgendaAttendee, pairs []TriagePair) (map[int64][]int64, error) {
	present := map[int64]bool{}
	for _, attendee := range attendees {
		if attendee.PersonID != nil {
			present[*attendee.PersonID] = true
		}
	}
	spaceRows, err := rowMap(ctx, c, "SELECT id, espace_id FROM canal")
	if err != nil {
		return nil, err
	}
	channelSpaces := map[int64]*int64{}
	for _, row := range spaceRows {
		channelSpaces[mustInt(row, "id")] = intPtr(row, "espace_id")
	}
	ouverts := map[int64][]int64{}
	for _, pair := range pairs {
		author := pair.Message.AuthorPersonID
		if author == nil || !present[*author] || pair.Message.ChannelID == nil {
			continue
		}
		switch pair.State.State {
		case core.StateToHandle, core.StateToConfirm, core.StateToValidate:
		default:
			continue
		}
		space := channelSpaces[*pair.Message.ChannelID]
		if (space == nil) != (ev.SpaceID == nil) || space != nil && ev.SpaceID != nil && *space != *ev.SpaceID {
			continue
		}
		ouverts[*author] = append(ouverts[*author], pair.Message.ID)
	}
	return ouverts, nil
}

// --- shared brief helpers (both views cut and count the same way) ---
func briefMore(tr *core.Translator, n int) *string {
	var text string
	if tr != nil {
		text = tr.M("msg.services_vues.more", core.IntParam("n", int64(n)))
	} else {
		text = fmt.Sprintf("and %d more", n)
	}
	return &text
}

// briefShortLocal renders a local ISO time as `11/12 09:30` (`_court`).
func briefShortLocal(local string) string {
	if len(local) < 16 {
		return "-"
	}
	return local[8:10] + "/" + local[5:7] + " " + local[11:16]
}

// briefRulesFor loads the rules and picks those a moment shows (`_regles`): at most ViewRulesShown,
// the rest counted.
func briefRulesFor(ctx context.Context, c *sql.Conn, moment string, targetSet core.RuleTargetSet, nowISO string, loc *time.Location, tr *core.Translator) ([]BriefRuleLine, *string, error) {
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
		more = briefMore(tr, left)
	}
	return out, more, nil
}

func briefListCut[T any](items []T, maximum int, tr *core.Translator) ([]T, *string) {
	cut, left := core.CutList(items, maximum)
	var more *string
	if left > 0 {
		more = briefMore(tr, left)
	}
	return cut, more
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
func briefLateReplies(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location,
	scope *core.SpaceScope) ([]briefLateMessage, error) {
	rows, err := rowMap(ctx, c,
		"SELECT m.id, m.objet, m.auteur_nom, m.statut, m.recu_le, m.echeance_relance, m.canal_id, "+
			"d.ne_jamais_relancer AS ne_jamais_relancer, d.etat AS dossier_etat "+
			"FROM message m LEFT JOIN dossier d ON d.id=m.dossier_id "+
			"WHERE m.statut IN ('a_repondre','propose') AND "+unsealedMessageCondition("m")) //nolint:misspell // stored message statuses, shared with Python: sent messages never retry
	if err != nil {
		return nil, err
	}
	delayDays := briefReplyLateDays(ctx, c)
	out := []briefLateMessage{}
	for _, row := range scopedRows(rows, "canal_id", scope) {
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

func agendaEventNotFound(ref string) error {
	short := strings.TrimSpace(ref)
	if len([]rune(short)) > 30 {
		short = string([]rune(short)[:30])
	}
	return &core.AppError{Code: "evenement_introuvable", Reason: "event \"" + short + "\": no match in the database (see `visum agenda list`)"} //nolint:misspell // catalogue internal code
}

// briefDayCases is `_dossiers`: the waiting cases late, due today or waiting for the owner.
func briefDayCases(rows []core.CaseRow, nowISO string, loc *time.Location) []BriefCaseDayLine {
	nowLocal := textValue(localPtr(nowISO, loc))
	out := []BriefCaseDayLine{}
	for _, row := range rows {
		reason := core.CaseReason(row.State, textValue(localPtr(row.Deadline, loc)), nowLocal)
		if reason == "" {
			continue
		}
		out = append(out, BriefCaseDayLine{CaseID: row.ID, Title: row.Title, Reason: reason})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return indexOfString(core.ViewCaseReasons, out[i].Reason) < indexOfString(core.ViewCaseReasons, out[j].Reason)
	})
	return out
}

// briefPointLineOf is `_point`: one open conversation with its last message and noted follow-up.
func briefPointLineOf(ctx context.Context, c *sql.Conn, entry ToHandleConversation, loc *time.Location, tr *core.Translator) (BriefPointLine, error) {
	line := BriefPointLine{
		Conversation: entry.Conversation, Title: entry.Title, ChannelType: entry.ChannelType,
		State: entry.State, Urgency: entry.Urgency, Messages: entry.Messages,
	}
	if len(entry.IDs) == 0 || entry.Conversation == nil {
		return line, nil
	}
	lastID := entry.IDs[len(entry.IDs)-1]
	row, err := oneRow(ctx, c, readableMessageByIDSQL(), lastID)
	if err != nil {
		return line, err
	}
	if row != nil {
		msgLine, err := briefMessageLineOf(ctx, c, row, entry.ChannelType, loc, tr)
		if err != nil {
			return line, err
		}
		line.LastMessage = msgLine
	}
	ownerRow, err := oneRow(ctx, c, "SELECT * FROM message WHERE canal_id=? AND (de_titulaire=1 OR emetteur IN ('titulaire','assistant','assistant_presume')) AND "+unsealedMessageCondition("message")+" ORDER BY recu_le DESC, id DESC LIMIT 1", *entry.Conversation) //nolint:misspell // stored sender values, shared with Python
	if err != nil {
		return line, err
	}
	if ownerRow != nil {
		word, err := briefMessageLineOf(ctx, c, ownerRow, entry.ChannelType, loc, tr)
		if err != nil {
			return line, err
		}
		line.OwnerLastWord = &word
	}
	propRow, err := oneRow(ctx, c, "SELECT id FROM proposition WHERE canal_id=? AND etat='ouverte' AND action='propose' AND "+unsealedProposalCondition("proposition")+" ORDER BY id DESC LIMIT 1", *entry.Conversation)
	if err != nil {
		return line, err
	}
	if propRow != nil {
		id := mustInt(propRow, "id")
		line.Proposal = &id
	}
	for _, id := range entry.IDs {
		historyRow, err := oneRow(ctx, c, "SELECT apres FROM historique WHERE table_nom='message' AND ligne_id=? AND champ='suite' ORDER BY id DESC LIMIT 1", id)
		if err != nil {
			return line, err
		}
		if historyRow == nil {
			continue
		}
		journalRow, err := oneRow(ctx, c, "SELECT titre FROM journal WHERE id=? AND "+unsealedJournalCondition("journal"), rowString(historyRow, "apres"))
		if err != nil {
			return line, err
		}
		if journalRow != nil {
			line.ToDo = textPtr(journalRow, "titre")
		}
	}
	args := make([]any, len(entry.IDs))
	for i, id := range entry.IDs {
		args[i] = id
	}
	ticketRow, err := oneRow(ctx, c, "SELECT ticket FROM journal WHERE ticket IS NOT NULL AND message_id IN ("+placeHolders(len(entry.IDs))+") AND "+unsealedJournalCondition("journal")+" ORDER BY id DESC LIMIT 1", args...)
	if err != nil {
		return line, err
	}
	if ticketRow == nil {
		ticketRow, err = oneRow(ctx, c,
			"SELECT valeur AS ticket FROM lien WHERE objet_table='message' AND systeme IN ('tracker','forge') AND objet_id IN ("+placeHolders(len(entry.IDs))+") ORDER BY id DESC LIMIT 1", args...)
		if err != nil {
			return line, err
		}
	}
	if ticketRow != nil {
		line.Ticket = textPtr(ticketRow, "ticket")
	}
	return line, nil
}
