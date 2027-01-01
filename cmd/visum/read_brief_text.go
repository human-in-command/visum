package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func briefCourt(local string) string {
	if len(local) < 16 {
		return "-"
	}
	return local[8:10] + "/" + local[5:7] + " " + local[11:16]
}

func briefCourtPtr(local *string) string {
	if local == nil {
		return "-"
	}
	return briefCourt(*local)
}

func briefDateLine(local string, tr *core.Translator) string {
	dayName := ""
	if at, err := time.Parse("2006-01-02", local[:min(10, len(local))]); err == nil {
		names := strings.Fields(tr.T("msg.services_vues.days")) //nolint:misspell // internal message key
		index := (int(at.Weekday()) + 6) % 7
		if index < len(names) {
			dayName = names[index]
		}
	}
	return tr.T("msg.services_vues.date", //nolint:misspell // internal message key and param names
		core.StringParam("jour", dayName), core.StringParam("le", briefCourt(local)))
}

func briefScreenSection(lines []string, name string, content []string, more *string, tr *core.Translator) []string {
	if len(content) == 0 && more == nil {
		return lines
	}
	lines = append(lines, "── "+tr.T("msg.services_vues.section_"+name)) //nolint:misspell // internal message key prefix
	lines = append(lines, content...)
	if more != nil {
		lines = append(lines, "   "+*more)
	}
	return lines
}

func briefDecisionText(label string, reason *string, source string, tr *core.Translator) string {
	parts := []string{screenSingleLine(label)}
	if why := screenSingleLine(textValue(reason)); why != "" {
		parts = append(parts, why)
	}
	text := strings.Join(parts, " — ")
	if source != "dit_titulaire" { //nolint:misspell // stored decision source, shared with Python
		text += " (" + tr.T("msg.services_vues.agent_note") + ")" //nolint:misspell // internal message key
	}
	return text
}

func briefMessageLineText(line store.BriefMessageLine) string {
	return fmt.Sprintf("     #%d %s, %s : %s", line.ID, screenSingleLine(line.Author), briefCourt(line.AtLocal),
		screenSingleLine(line.Excerpt))
}

func briefRulesLines(lines []store.BriefRuleLine, tr *core.Translator) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = fmt.Sprintf("   #%d %s (%s)", line.ID, screenSingleLine(line.Text), tr.Value(line.Source))
	}
	return out
}

func briefCollectedSources(lines []store.BriefSourceLine) []string {
	type folded struct {
		connector string
		atLocal   *string
	}
	order := []folded{}
	index := map[string]int{}
	for _, line := range lines {
		conn := core.ConnectorOfPassLabel(line.Connector)
		pos, seen := index[conn]
		if !seen {
			index[conn] = len(order)
			var at *string
			if line.AtLocal != nil && *line.AtLocal != "" {
				v := *line.AtLocal
				at = &v
			}
			order = append(order, folded{connector: conn, atLocal: at})
			continue
		}
		if order[pos].atLocal == nil {
			continue
		}
		if line.AtLocal == nil || *line.AtLocal == "" {
			order[pos].atLocal = nil
			continue
		}
		if briefTimeBefore(*line.AtLocal, *order[pos].atLocal) {
			v := *line.AtLocal
			order[pos].atLocal = &v
		}
	}
	out := make([]string, len(order))
	for i, item := range order {
		out[i] = fmt.Sprintf("%s %s", item.connector, briefCourtPtr(item.atLocal))
	}
	return out
}

func briefTimeBefore(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339, a)
	tb, errB := time.Parse(time.RFC3339, b)
	if errA == nil && errB == nil {
		return ta.Before(tb)
	}
	return a < b
}

func briefDayScreen(result store.BriefDayResult, native nativeRead) []string {
	tr := native.rt.tr
	sources := briefCollectedSources(result.LastCollected)
	lines := []string{
		briefDateLine(textValue(result.NowLocal), tr),
		result.Instruction,
		tr.T("msg.services_vues.collected", core.StringParam("sources", orDash(screenSingleLine(strings.Join(sources, ", "))))), //nolint:misspell // internal message key and param name
	}
	if result.Onboarding != nil {
		content := make([]string, len(result.Onboarding.Lines))
		for i, line := range result.Onboarding.Lines {
			content[i] = "   " + screenSingleLine(line)
		}
		lines = briefScreenSection(lines, "mise_en_service", content, nil, tr) //nolint:misspell // internal section name, shared with Python
	}
	urgencies := make([]string, len(result.Urgencies))
	for i, line := range result.Urgencies {
		urgencies[i] = "   ! " + screenSingleLine(line)
	}
	lines = briefScreenSection(lines, "urgences", urgencies, result.MoreUrgencies, tr) //nolint:misspell // internal section name, shared with Python
	agenda := make([]string, len(result.Agenda))
	for i, event := range result.Agenda {
		agenda[i] = briefAgendaScreenLine(event, tr)
	}
	lines = briefScreenSection(lines, "agenda", agenda, result.MoreMeetings, tr)
	points := []string{}
	for _, point := range result.OpenPoints {
		points = append(points, briefPointScreenLines(point, tr)...)
	}
	lines = briefScreenSection(lines, "points", points, result.MoreOpenPoints, tr) //nolint:misspell // internal section name, shared with Python
	if result.DeferredQualification != nil {
		names := []string{}
		for _, contact := range result.DeferredQualification.Contacts {
			names = append(names, contact.Name)
		}
		for _, subject := range result.DeferredQualification.Subjects {
			names = append(names, subject.Name)
		}
		content := []string{"   " + screenSingleLine(strings.Join(names, ", "))}
		for _, command := range result.DeferredQualification.NextCommands {
			content = append(content, "     → "+screenSingleLine(command))
		}
		lines = briefScreenSection(lines, "qualification_differee", content, nil, tr) //nolint:misspell // internal section name, shared with Python
	}
	cases := make([]string, len(result.Cases))
	for i, entry := range result.Cases {
		cases[i] = fmt.Sprintf("   #%d %s · %s", entry.CaseID, screenSingleLine(entry.Title),
			tr.T("msg.services_vues.case_"+entry.Reason)) //nolint:misspell // internal message key prefix
	}
	lines = briefScreenSection(lines, "dossiers", cases, result.MoreCases, tr) //nolint:misspell // internal section name, shared with Python
	suites := make([]string, len(result.FollowUps))
	for i, suite := range result.FollowUps {
		suites[i] = briefFollowUpLine(suite.MessageID, textValue(suite.Title), textValue(suite.Author),
			textValue(suite.ToDo), textValue(suite.Ticket), suite.RetryLocal)
	}
	lines = briefScreenSection(lines, "suites", suites, result.MoreFollowUps, tr) //nolint:misspell // internal section name, shared with Python
	closed := make([]string, len(result.ClosedNoReply))
	for i, entry := range result.ClosedNoReply {
		closed[i] = briefFollowUpLine(entry.MessageID, textValue(entry.Title), textValue(entry.Author),
			"", textValue(entry.Ticket), entry.ReceivedLocal)
	}
	lines = briefScreenSection(lines, "clos_sans_reponse", closed, result.MoreClosedNoReply, tr) //nolint:misspell // internal section name, shared with Python
	awaiting := make([]string, len(result.Awaiting))
	for i, entry := range result.Awaiting {
		title := orDash(screenSingleLine(textValue(entry.Title)))
		awaiting[i] = fmt.Sprintf("   %s · %s · %s", title, briefCourtPtr(entry.AtLocal),
			tr.T("msg.services_vues.conversation", core.IntParam("id", derefInt(entry.Conversation)))) //nolint:misspell // internal message key and param name
	}
	lines = briefScreenSection(lines, "attente", awaiting, result.MoreAwaiting, tr) //nolint:misspell // internal section name, shared with Python
	toRead := make([]string, len(result.ToRead))
	for i, entry := range result.ToRead {
		title := orDash(screenSingleLine(textValue(entry.Title)))
		toRead[i] = fmt.Sprintf("   %s · %s", title,
			tr.T("msg.services_vues.conversation", core.IntParam("id", derefInt(entry.Conversation)))) //nolint:misspell // internal message key and param name
	}
	lines = briefScreenSection(lines, "a_lire", toRead, result.MoreToRead, tr) //nolint:misspell // internal section name, shared with Python
	drafts := []string{}
	for _, draft := range result.Drafts {
		drafts = append(drafts, fmt.Sprintf("   %s · %s", screenSingleLine(textValue(draft.Recipients)),
			tr.T("msg.services_vues.proposal", core.IntParam("id", draft.Proposal)))) //nolint:misspell // internal message key and param name
		if draft.Note != "" {
			drafts = append(drafts, "     "+screenSingleLine(draft.Note))
		}
	}
	lines = briefScreenSection(lines, "brouillons", drafts, result.MoreDrafts, tr) //nolint:misspell // internal section name, shared with Python
	sent := make([]string, len(result.SentToday))
	for i, line := range result.SentToday {
		sent[i] = briefSentScreenLine(line, tr)
	}
	lines = briefScreenSection(lines, "envoyes_du_jour", sent, result.MoreSentToday, tr)                 //nolint:misspell // internal section name, shared with Python
	lines = briefScreenSection(lines, "regles", briefRulesLines(result.Rules, tr), result.MoreRules, tr) //nolint:misspell // internal section name, shared with Python
	return append(lines, result.InFull)
}

func briefSentScreenLine(line store.BriefSentLine, tr *core.Translator) string {
	parts := []string{orDash(screenSingleLine(textValue(line.Recipients))), briefCourtPtr(line.AtLocal)}
	if line.Proposal != nil {
		parts = append(parts, tr.T("msg.services_vues.proposal", core.IntParam("id", *line.Proposal))) //nolint:misspell // internal message key and param name
	}
	if line.Simulated {
		parts = append(parts, tr.T("msg.services_vues.simulated")) //nolint:misspell // internal message key
	}
	return "   " + strings.Join(parts, " · ")
}

// 0 when the id is absent.
func derefInt(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func briefFollowUpLine(id int64, title, author, toDo, ticket, whenLocal string) string {
	name := screenSingleLine(title)
	if name == "" {
		name = screenSingleLine(author)
	}
	notes := []string{}
	for _, note := range []string{toDo, ticket} {
		if note = screenSingleLine(note); note != "" {
			notes = append(notes, note)
		}
	}
	if whenLocal != "" {
		notes = append(notes, briefCourt(whenLocal))
	}
	return fmt.Sprintf("   #%d %s · %s", id, name, strings.Join(notes, " · "))
}

func briefAgendaScreenLine(event store.BriefAgendaLine, tr *core.Translator) string {
	notes := []string{}
	isBlock := event.Block != nil && *event.Block
	if !isBlock {
		notes = append(notes, orDash(screenSingleLine(textValue(event.Organizer))))
	}
	if event.Cancelled {
		notes = append(notes, tr.T("msg.services_vues.cancelled")) //nolint:misspell // internal message key
	}
	if event.Decision != nil {
		notes = append(notes, briefDecisionText(event.Decision.Label, event.Decision.Reason, event.Decision.Source, tr))
	}
	if len(event.ConflictsWith) > 0 {
		ids := make([]string, len(event.ConflictsWith))
		for i, id := range event.ConflictsWith {
			ids[i] = formatScreenInt(id)
		}
		notes = append(notes, tr.T("msg.services_vues.conflict", core.StringParam("ids", strings.Join(ids, ", ")))) //nolint:misspell // internal message key and param name
	}
	if !isBlock && !event.Cancelled {
		notes = append(notes, tr.T("msg.services_vues.meeting", core.IntParam("id", event.ID))) //nolint:misspell // internal message key and param name
	}
	when := tr.T("msg.services_vues.all_day") //nolint:misspell // internal message key
	if !event.AllDay {
		when = fmt.Sprintf("%s-%s", briefClock(textValue(event.StartLocal)), briefClock(textValue(event.EndLocal)))
	}
	parts := append([]string{orDash(screenSingleLine(textValue(event.Subject)))}, notes...)
	return fmt.Sprintf("   %s %s", when, strings.Join(parts, " · "))
}

func briefClock(local string) string {
	if len(local) < 16 {
		return "-"
	}
	return local[11:16]
}

func orDash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}

func formatScreenInt(id int64) string {
	return int64Text(id)
}

func briefPointScreenLines(point store.BriefPointLine, tr *core.Translator) []string {
	title := screenSingleLine(textValue(point.Title))
	if title == "" {
		title = fmt.Sprintf("#%d", derefInt(point.Conversation))
	}
	mark := " "
	if point.Urgency == "immediate" {
		mark = "!"
	}
	several := ""
	if point.Messages > 1 {
		several = tr.T("msg.services_vues.several", core.IntParam("n", int64(point.Messages))) //nolint:misspell // internal message key and param name
	}
	lines := []string{fmt.Sprintf(" %s %s · %s%s", mark, title, tr.Value(point.State), several)}
	lines = append(lines, briefMessageLineText(point.LastMessage))
	if point.OwnerLastWord != nil {
		lines = append(lines, briefMessageLineText(*point.OwnerLastWord))
	}
	notes := []string{}
	if point.Proposal != nil {
		notes = append(notes, tr.T("msg.services_vues.draft", core.IntParam("id", *point.Proposal))) //nolint:misspell // internal message key and param name
	}
	if point.ToDo != nil && *point.ToDo != "" {
		notes = append(notes, *point.ToDo)
	}
	if point.Ticket != nil && *point.Ticket != "" {
		notes = append(notes, *point.Ticket)
	}
	if len(notes) > 0 {
		lines = append(lines, "     → "+screenSingleLine(strings.Join(notes, " · ")))
	}
	return lines
}

func briefMeetingScreen(result store.BriefMeetingResult, native nativeRead) []string {
	tr := native.rt.tr
	event := result.Event
	lines := []string{fmt.Sprintf("%s · %s-%s · %s", screenSingleLine(textValue(event.Subject)),
		briefCourtPtr(event.StartLocal), briefClock(textValue(event.EndLocal)),
		orDash(screenSingleLine(textValue(event.Organizer))))}
	if event.Cancelled {
		lines = append(lines, "! "+tr.T("msg.services_vues.cancelled")) //nolint:misspell // internal message key
	}
	if event.OwnerAnswer != nil && *event.OwnerAnswer != "" && *event.OwnerAnswer != "organizer" {
		lines = append(lines, tr.T("msg.services_vues.owner_answer", //nolint:misspell // internal message key and param name
			core.StringParam("reponse", screenSingleLine(tr.Value(*event.OwnerAnswer))))) //nolint:misspell // locale parameter name shared with Python
	}
	if event.Decision != nil {
		dit := briefDecisionText(event.Decision.Label, event.Decision.Reason, event.Decision.Source, tr)
		if event.Decision.Decision == "annulee_organisateur" { //nolint:misspell // stored decision value, shared with Python
			lines = append(lines, "! "+dit)
		} else {
			lines = append(lines, tr.T("msg.services_vues.owner_decision", core.StringParam("decision", dit))) //nolint:misspell // internal message key and param name
		}
	}
	presentNames := []string{}
	for _, attendee := range result.Attendees {
		name := screenSingleLine(attendee.Name)
		if attendee.Answer != nil && *attendee.Answer != "" {
			name += " (" + screenSingleLine(tr.Value(*attendee.Answer)) + ")"
		}
		presentNames = append(presentNames, name)
	}
	presentContent := []string{}
	if len(presentNames) > 0 {
		presentContent = []string{"   " + strings.Join(presentNames, ", ")}
	}
	lines = briefScreenSection(lines, "presents", presentContent, result.MoreAttendees, tr) //nolint:misspell // internal section name, shared with Python
	qui := briefMeetingPeopleLines(result, tr)
	more := result.MorePeople
	if more == nil {
		more = result.NoExchanges
	}
	lines = briefScreenSection(lines, "echanges", qui, more, tr)                                         //nolint:misspell // internal section name, shared with Python
	lines = briefScreenSection(lines, "regles", briefRulesLines(result.Rules, tr), result.MoreRules, tr) //nolint:misspell // internal section name, shared with Python
	return lines
}

func briefMeetingPeopleLines(result store.BriefMeetingResult, tr *core.Translator) []string {
	qui := []string{}
	for _, person := range result.People {
		notes := []string{}
		if len(person.OpenMessages) > 0 {
			last := person.OpenMessages
			if len(last) > 3 {
				last = last[len(last)-3:]
			}
			ids := make([]string, len(last))
			for i, id := range last {
				ids[i] = formatScreenInt(id)
			}
			notes = append(notes, tr.T("msg.services_vues.open_with", //nolint:misspell // internal message key and param names
				core.StringParam("ids", strings.Join(ids, ", ")), core.IntParam("n", int64(len(person.OpenMessages)))))
		}
		for _, ref := range person.Cases {
			notes = append(notes, tr.T("msg.services_vues.case", //nolint:misspell // internal message key and param names
				core.IntParam("id", ref.ID), core.StringParam("titre", screenSingleLine(textValue(ref.Title)))))
		}
		if len(notes) > 0 || len(person.Exchanges) > 0 {
			qui = append(qui, "   "+strings.Join(append([]string{screenSingleLine(person.Name)}, notes...), " · "))
			for _, line := range person.Exchanges {
				qui = append(qui, briefMessageLineText(line))
			}
		}
	}
	return qui
}
