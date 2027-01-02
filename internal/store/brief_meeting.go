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

type BriefMeetingDecisionLine struct {
	ID         int64   `json:"id"`
	Decision   string  `json:"decision"`
	Label      string  `json:"label"`
	Source     string  `json:"source"`
	Reason     *string `json:"reason"`
	SinceLocal *string `json:"since_local"`
	Scope      string  `json:"scope"`
}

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

type BriefAttendeeLine struct {
	Name   string  `json:"name"`
	Answer *string `json:"answer,omitempty"`
	Role   *string `json:"role,omitempty"`
}

type BriefMessageLine struct {
	ID      int64  `json:"id"`
	Author  string `json:"author"`
	AtLocal string `json:"at_local"`
	Excerpt string `json:"excerpt"`
}

type BriefCaseRef struct {
	ID    int64   `json:"id"`
	Title *string `json:"title"`
}

type BriefPersonLine struct {
	ID           int64              `json:"id"`
	Name         string             `json:"name"`
	Slug         string             `json:"slug"`
	Exchanges    []BriefMessageLine `json:"exchanges,omitempty"`
	OpenMessages []int64            `json:"open_messages,omitempty"`
	Cases        []BriefCaseRef     `json:"cases,omitempty"`
}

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

// Sealed-only cases are hidden (#695).
func briefPersonCasesSQL() string {
	return "SELECT d.id, d.titre FROM dossier d JOIN dossier_personne x ON x.dossier_id=d.id WHERE x.personne_id=? " +
		"AND d.etat IN ('ouvert','attente_titulaire','attente_tiers') AND " + unsealedCaseCondition("d") + " ORDER BY d.id DESC LIMIT ?" //nolint:misspell // stored case states, shared with Python
}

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
		line, err := briefMeetingPeopleLine(ctx, c, row, personID, exchanges, ouverts)
		if err != nil {
			return nil, nil, err
		}
		people = append(people, line)
	}
	var more *string
	if leftPeople > 0 {
		more = briefMore(tr, leftPeople)
	}
	return people, more, nil
}

func briefMeetingPeopleLine(ctx context.Context, c *sql.Conn, row map[string]any, personID int64, exchanges []BriefMessageLine, ouverts map[int64][]int64) (BriefPersonLine, error) {
	caseRows, err := rowMap(ctx, c, "SELECT d.id, d.titre FROM dossier d JOIN dossier_personne x ON x.dossier_id=d.id WHERE x.personne_id=? AND d.etat IN ('ouvert','attente_titulaire','attente_tiers') AND "+unsealedCaseCondition("d")+" ORDER BY d.id DESC LIMIT ?", personID, core.ViewShortList) //nolint:misspell // stored case states, shared with Python
	if err != nil {
		return BriefPersonLine{}, err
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
	return line, nil
}

func (d *DB) BriefMeeting(ctx context.Context, ref string, nowISO string, loc *time.Location, tr *core.Translator) (BriefMeetingResult, error) {
	result := BriefMeetingResult{View: "meeting", Attendees: []BriefAttendeeLine{}, Rules: []BriefRuleLine{}}
	pairs, err := d.TriageList(ctx, TriageOptions{})
	if err != nil {
		return BriefMeetingResult{}, err
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		ev, line, err := briefMeetingEventOf(ctx, c, ref, loc)
		if err != nil {
			return err
		}
		result.Event = line
		others, err := briefOtherAttendees(ctx, c, *ev)
		if err != nil {
			return err
		}
		shown, more := briefAttendeeLines(others, tr)
		result.Attendees = append(result.Attendees, shown...)
		result.MoreAttendees = more
		if err := briefMeetingExchanges(ctx, c, &result, *ev, others, pairs, nowISO, loc, tr); err != nil {
			return err
		}
		rules, moreRules, err := briefRulesFor(ctx, c, "meeting", briefMeetingTargets(*ev, others), nowISO, loc, tr)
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

func briefOpenWithThem(ctx context.Context, c *sql.Conn, ev core.AgendaEvent, attendees []core.AgendaAttendee, pairs []TriagePair) (map[int64][]int64, error) {
	present := map[int64]bool{}
	for _, attendee := range attendees {
		if attendee.PersonID != nil {
			present[*attendee.PersonID] = true
		}
	}
	eligible, channelIDs := briefOpenEligiblePairs(present, pairs)
	if len(channelIDs) == 0 {
		return map[int64][]int64{}, nil
	}
	channelSpaces, err := queryIntNullIntMap(ctx, c, channelIDs,
		"SELECT id, espace_id FROM canal WHERE id IN (", ")")
	if err != nil {
		return nil, err
	}
	ouverts := map[int64][]int64{}
	for _, pair := range eligible {
		space := channelSpaces[*pair.Message.ChannelID]
		if (space == nil) != (ev.SpaceID == nil) || space != nil && ev.SpaceID != nil && *space != *ev.SpaceID {
			continue
		}
		ouverts[*pair.Message.AuthorPersonID] = append(ouverts[*pair.Message.AuthorPersonID], pair.Message.ID)
	}
	return ouverts, nil
}

func briefOpenEligiblePairs(present map[int64]bool, pairs []TriagePair) ([]TriagePair, []int64) {
	if len(present) == 0 {
		return nil, nil
	}
	eligible := make([]TriagePair, 0)
	channelIDs := make([]int64, 0)
	seen := map[int64]bool{}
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
		eligible = append(eligible, pair)
		cid := *pair.Message.ChannelID
		if !seen[cid] {
			seen[cid] = true
			channelIDs = append(channelIDs, cid)
		}
	}
	return eligible, channelIDs
}

func briefMore(tr *core.Translator, n int) *string {
	var text string
	if tr != nil {
		text = tr.M("msg.services_vues.more", core.IntParam("n", int64(n)))
	} else {
		text = fmt.Sprintf("and %d more", n)
	}
	return &text
}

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
	for _, rule := range cut {
		out = append(out, briefRuleLineOf(rule, loc))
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
		if row != nil {
			line.OwnerLastWordBefore = briefMessageBefore(rowString(ownerRow, "recu_le"), mustInt(ownerRow, "id"),
				rowString(row, "recu_le"), mustInt(row, "id"))
		}
	}
	propRow, err := oneRow(ctx, c, "SELECT id FROM proposition WHERE canal_id=? AND etat='ouverte' AND action='propose' AND "+unsealedProposalCondition("proposition")+" ORDER BY id DESC LIMIT 1", *entry.Conversation)
	if err != nil {
		return line, err
	}
	if propRow != nil {
		id := mustInt(propRow, "id")
		line.Proposal = &id
	}
	todo, err := briefPointToDoOnConn(ctx, c, entry.IDs)
	if err != nil {
		return line, err
	}
	line.ToDo = todo
	ticket, err := briefPointLineOfTicket(ctx, c, entry.IDs)
	if err != nil {
		return line, err
	}
	line.Ticket = ticket
	return line, nil
}

func briefPointToDoOnConn(ctx context.Context, c *sql.Conn, ids []int64) (*string, error) {
	latest := map[int64]string{}
	err := queryIntChunks(ctx, c, uniqueInt64s(ids),
		"SELECT ligne_id, apres FROM historique WHERE table_nom='message' AND champ='suite' AND ligne_id IN (",
		") ORDER BY id DESC",
		func(rows *sql.Rows) error {
			var lineID int64
			var after sql.NullString
			if err := rows.Scan(&lineID, &after); err != nil {
				return err
			}
			if _, seen := latest[lineID]; !seen {
				latest[lineID] = after.String
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	journalIDs := briefFollowJournalIDs(ids, latest)
	if len(journalIDs) == 0 {
		return nil, nil
	}
	titles, err := queryIntNullTextPtrMap(ctx, c, journalIDs,
		"SELECT id, titre FROM journal WHERE id IN (", ") AND "+unsealedJournalCondition("journal"))
	if err != nil {
		return nil, err
	}
	return briefSelectPointToDo(ids, latest, titles), nil
}

func briefFollowJournalIDs(ids []int64, latest map[int64]string) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0)
	for _, id := range ids {
		jid, ok := followJournalID(latest[id])
		if ok && !seen[jid] {
			seen[jid] = true
			out = append(out, jid)
		}
	}
	return out
}

func briefSelectPointToDo(ids []int64, latest map[int64]string, titles map[int64]*string) *string {
	var todo *string
	for _, id := range ids {
		jid, ok := followJournalID(latest[id])
		if !ok {
			continue
		}
		if title, found := titles[jid]; found {
			todo = title
		}
	}
	return todo
}

func briefMessageBefore(ownerAt string, ownerID int64, lastAt string, lastID int64) bool {
	if ownerAt != "" && lastAt != "" {
		ot, errO := core.ParseUTC(ownerAt)
		lt, errL := core.ParseUTC(lastAt)
		if errO == nil && errL == nil {
			if !ot.Equal(lt) {
				return ot.Before(lt)
			}
			return ownerID < lastID
		}
		if ownerAt != lastAt {
			return ownerAt < lastAt
		}
	}
	return ownerID < lastID
}

func briefPointLineOfTicket(ctx context.Context, c *sql.Conn, ids []int64) (*string, error) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	ticketRow, err := oneRow(ctx, c, "SELECT ticket FROM journal WHERE ticket IS NOT NULL AND message_id IN ("+placeHolders(len(ids))+") AND "+unsealedJournalCondition("journal")+" ORDER BY id DESC LIMIT 1", args...)
	if err != nil {
		return nil, err
	}
	if ticketRow == nil {
		ticketRow, err = oneRow(ctx, c,
			"SELECT valeur AS ticket FROM lien WHERE objet_table='message' AND systeme IN ('tracker','forge') AND objet_id IN ("+placeHolders(len(ids))+") ORDER BY id DESC LIMIT 1", args...)
		if err != nil {
			return nil, err
		}
	}
	if ticketRow == nil {
		return nil, nil
	}
	return textPtr(ticketRow, "ticket"), nil
}
