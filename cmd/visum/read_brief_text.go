// The text screens of the two brief views (ported from `texte`, `_texte_jour` and
// `_texte_reunion` of `assistant/services_vues.py`): the day as a letter, the meeting as a
// briefing card. Written in the active language; the JSON answers carry the same data.
package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// briefCourt is `_court`: "2026-12-11T09:30+01:00" -> "11/12 09:30".
func briefCourt(local string) string {
	if len(local) < 16 {
		return "-"
	}
	return local[8:10] + "/" + local[5:7] + " " + local[11:16]
}

// briefCourtPtr is _court of an optional local time.
func briefCourtPtr(local *string) string {
	if local == nil {
		return "-"
	}
	return briefCourt(*local)
}

// briefDateLine is `_date`: "Wednesday 16/12 02:42".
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

// briefScreenSection is `_section`: a titled block when it holds anything.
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

// briefDecisionText is `_dit`: the decision said, with its reason and its agent-note mark.
func briefDecisionText(label string, reason *string, source string, tr *core.Translator) string {
	parts := []string{label}
	if reason != nil && *reason != "" {
		parts = append(parts, *reason)
	}
	text := strings.Join(parts, " — ")
	if source != "dit_titulaire" { //nolint:misspell // stored decision source, shared with Python
		text += " (" + tr.T("msg.services_vues.agent_note") + ")" //nolint:misspell // internal message key
	}
	return text
}

// briefMessageLineText is `_ligne_message`.
func briefMessageLineText(line store.BriefMessageLine) string {
	return fmt.Sprintf("     #%d %s, %s : %s", line.ID, line.Author, briefCourt(line.AtLocal), line.Excerpt)
}

// briefRulesLines is `_lignes_regles`.
func briefRulesLines(lines []store.BriefRuleLine) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = fmt.Sprintf("   #%d %s", line.ID, line.Text)
	}
	return out
}

// briefDayScreen is `_texte_jour`.
func briefDayScreen(result store.BriefDayResult, native nativeRead) []string {
	tr := native.rt.tr
	sources := []string{}
	for _, line := range result.LastCollected {
		sources = append(sources, fmt.Sprintf("%s %s", line.Connector, briefCourtPtr(line.AtLocal)))
	}
	lines := []string{
		briefDateLine(textValue(result.NowLocal), tr),
		result.Instruction,
		tr.T("msg.services_vues.collected", core.StringParam("sources", orDash(strings.Join(sources, ", ")))), //nolint:misspell // internal message key and param name
	}
	if result.Onboarding != nil {
		content := make([]string, len(result.Onboarding.Lines))
		for i, line := range result.Onboarding.Lines {
			content[i] = "   " + line
		}
		lines = briefScreenSection(lines, "mise_en_service", content, nil, tr) //nolint:misspell // internal section name, shared with Python
	}
	urgencies := make([]string, len(result.Urgencies))
	for i, line := range result.Urgencies {
		urgencies[i] = "   ! " + line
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
		content := []string{"   " + strings.Join(names, ", ")}
		for _, command := range result.DeferredQualification.NextCommands {
			content = append(content, "     → "+command)
		}
		lines = briefScreenSection(lines, "qualification_differee", content, nil, tr) //nolint:misspell // internal section name, shared with Python
	}
	cases := make([]string, len(result.Cases))
	for i, entry := range result.Cases {
		cases[i] = fmt.Sprintf("   #%d %s · %s", entry.CaseID, entry.Title,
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
		title := textValue(entry.Title)
		if title == "" {
			title = "-"
		}
		awaiting[i] = fmt.Sprintf("   %s · %s · %s", title, briefCourtPtr(entry.AtLocal),
			tr.T("msg.services_vues.conversation", core.IntParam("id", derefInt(entry.Conversation)))) //nolint:misspell // internal message key and param name
	}
	lines = briefScreenSection(lines, "attente", awaiting, result.MoreAwaiting, tr) //nolint:misspell // internal section name, shared with Python
	toRead := make([]string, len(result.ToRead))
	for i, entry := range result.ToRead {
		title := textValue(entry.Title)
		if title == "" {
			title = "-"
		}
		toRead[i] = fmt.Sprintf("   %s · %s", title,
			tr.T("msg.services_vues.conversation", core.IntParam("id", derefInt(entry.Conversation)))) //nolint:misspell // internal message key and param name
	}
	lines = briefScreenSection(lines, "a_lire", toRead, result.MoreToRead, tr) //nolint:misspell // internal section name, shared with Python
	drafts := make([]string, len(result.Drafts))
	for i, draft := range result.Drafts {
		drafts[i] = fmt.Sprintf("   %s · %s", textValue(draft.Recipients),
			tr.T("msg.services_vues.proposal", core.IntParam("id", draft.Proposal))) //nolint:misspell // internal message key and param name
	}
	lines = briefScreenSection(lines, "brouillons", drafts, result.MoreDrafts, tr)                   //nolint:misspell // internal section name, shared with Python
	lines = briefScreenSection(lines, "regles", briefRulesLines(result.Rules), result.MoreRules, tr) //nolint:misspell // internal section name, shared with Python
	return append(lines, result.InFull)
}

// derefInt is an optional id as its number, 0 when absent.
func derefInt(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

// briefFollowUpLine is one suites or closed-without-reply line of the day screen.
func briefFollowUpLine(id int64, title, author, toDo, ticket, whenLocal string) string {
	name := title
	if name == "" {
		name = author
	}
	notes := []string{}
	for _, note := range []string{toDo, ticket} {
		if note != "" {
			notes = append(notes, note)
		}
	}
	if whenLocal != "" {
		notes = append(notes, briefCourt(whenLocal))
	}
	return fmt.Sprintf("   #%d %s · %s", id, name, strings.Join(notes, " · "))
}

// briefAgendaScreenLine is one meeting line of the day screen.
func briefAgendaScreenLine(event store.BriefAgendaLine, tr *core.Translator) string {
	notes := []string{}
	isBlock := event.Block != nil && *event.Block
	if !isBlock {
		notes = append(notes, textValue(event.Organizer))
		if notes[0] == "" {
			notes[0] = "-"
		}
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
	parts := append([]string{orDash(textValue(event.Subject))}, notes...)
	return fmt.Sprintf("   %s %s", when, strings.Join(parts, " · "))
}

// briefClock is the HH:MM of a local ISO time.
func briefClock(local string) string {
	if len(local) < 16 {
		return "-"
	}
	return local[11:16]
}

// orDash is a shown text or "-".
func orDash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}

// formatScreenInt is a decimal id as written in a screen line.
func formatScreenInt(id int64) string {
	return int64Text(id)
}

// briefPointScreenLines is `_point` as screen lines.
func briefPointScreenLines(point store.BriefPointLine, tr *core.Translator) []string {
	title := textValue(point.Title)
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
		lines = append(lines, "     → "+strings.Join(notes, " · "))
	}
	return lines
}

// briefMeetingScreen is `_texte_reunion`.
func briefMeetingScreen(result store.BriefMeetingResult, native nativeRead) []string {
	tr := native.rt.tr
	event := result.Event
	lines := []string{fmt.Sprintf("%s · %s-%s · %s", textValue(event.Subject),
		briefCourtPtr(event.StartLocal), briefClock(textValue(event.EndLocal)), orDash(textValue(event.Organizer)))}
	if event.Cancelled {
		lines = append(lines, "! "+tr.T("msg.services_vues.cancelled")) //nolint:misspell // internal message key
	}
	if event.OwnerAnswer != nil && *event.OwnerAnswer != "" && *event.OwnerAnswer != "organizer" {
		lines = append(lines, tr.T("msg.services_vues.owner_answer", //nolint:misspell // internal message key and param name
			core.StringParam("reponse", tr.Value(*event.OwnerAnswer)))) //nolint:misspell // locale parameter name shared with Python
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
		name := attendee.Name
		if attendee.Answer != nil && *attendee.Answer != "" {
			name += " (" + tr.Value(*attendee.Answer) + ")"
		}
		presentNames = append(presentNames, name)
	}
	presentContent := []string{}
	if len(presentNames) > 0 {
		presentContent = []string{"   " + strings.Join(presentNames, ", ")}
	}
	lines = briefScreenSection(lines, "presents", presentContent, result.MoreAttendees, tr) //nolint:misspell // internal section name, shared with Python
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
				core.IntParam("id", ref.ID), core.StringParam("titre", textValue(ref.Title))))
		}
		if len(notes) > 0 || len(person.Exchanges) > 0 {
			qui = append(qui, "   "+strings.Join(append([]string{person.Name}, notes...), " · "))
			for _, line := range person.Exchanges {
				qui = append(qui, briefMessageLineText(line))
			}
		}
	}
	more := result.MorePeople
	if more == nil {
		more = result.NoExchanges
	}
	lines = briefScreenSection(lines, "echanges", qui, more, tr)                                     //nolint:misspell // internal section name, shared with Python
	lines = briefScreenSection(lines, "regles", briefRulesLines(result.Rules), result.MoreRules, tr) //nolint:misspell // internal section name, shared with Python
	return lines
}
