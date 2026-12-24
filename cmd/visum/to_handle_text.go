// The text screens of the native `visum to-handle` command (ported from `texte_a_traiter`
// and `_texte_attente` of `assistant/services_etat.py`): the grouped-conversations screen and
// the awaiting-reply screen. The other views keep the generic rendering, as the reference
// does. Written in the active language; local times, relative ages and working-day deadlines.
package main

import (
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// screenSectionNames are the sections of the screen in order: internal name, store key.
var screenSectionNames = [][2]string{
	{"a_traiter", core.ConversationSectionToHandle},              //nolint:misspell // internal section name, shared with Python
	{"premiers_contacts", core.ConversationSectionFirstContacts}, //nolint:misspell // internal section name, shared with Python
	{"a_confirmer", core.ConversationSectionToConfirm},           //nolint:misspell // internal section name, shared with Python
	{"a_lire", core.ConversationSectionToRead},                   //nolint:misspell // internal section name, shared with Python
	{"informatifs", core.ConversationSectionInformational},       //nolint:misspell // internal section name, shared with Python
	{"traites", core.ConversationSectionHandled},                 //nolint:misspell // internal section name, shared with Python
}

// toHandleScreen is `texte_a_traiter` for the conversations view.
func toHandleScreen(result store.ToHandleResult, native nativeRead) []string {
	tr := native.rt.tr
	nowISO := core.ToUTCISO(native.now)
	lines := []string{}
	if result.Onboarding != nil {
		lines = append(lines, "── "+tr.T("msg.services_etat.th_section_mise_en_service")) //nolint:misspell // message key, shared with Python
		for _, line := range result.Onboarding.Lines {
			lines = append(lines, "   "+line)
		}
	}
	counts := result.Counts
	lines = append(lines, tr.T("msg.services_etat.th_summary",
		core.IntParam("a_traiter", int64(result.Total)),
		core.IntParam("a_confirmer", int64(counts[core.ConversationSectionToConfirm])),
		core.IntParam("a_lire", int64(counts[core.ConversationSectionToRead])),
		core.IntParam("dossiers", int64(result.CasesWaiting)))) //nolint:misspell // message parameter names, shared with Python
	if result.Hidden != nil {
		lines = append(lines, *result.Hidden)
	}
	for _, section := range screenSectionNames {
		list := result.Sections[section[1]]
		if len(list) == 0 {
			continue
		}
		lines = append(lines, "── "+tr.T("msg.services_etat.th_section_"+section[0]))
		for _, entry := range list {
			lines = append(lines, toHandleScreenLine(entry, section[0], native, nowISO))
			for _, note := range entry.Notes {
				lines = append(lines, "     → "+note)
			}
		}
	}
	if len(result.Cases) > 0 {
		lines = append(lines, "── "+tr.T("msg.services_etat.th_section_dossiers")) //nolint:misspell // message key, shared with Python
		for _, entry := range result.Cases {
			note := ""
			if entry.NewMessages > 0 {
				note = " · " + tr.T("msg.services_etat.th_case_new", core.IntParam("n", int64(entry.NewMessages))) //nolint:misspell // message key, shared with Python
			}
			lines = append(lines, fmt.Sprintf("   #%-6d %s %s · %s%s",
				entry.CaseID, screenCell(entry.Title, 28), tr.Value(entry.CaseState),
				deadlineText(entry.WorkingDays, tr), note))
		}
	}
	for _, section := range []struct {
		name   string
		suites []store.SuiteEntry
		closed []store.NoReplyEntry
	}{
		{"suites", result.Suites, nil},
		{"clos_sans_reponse", nil, result.ClosedNoReply}, //nolint:misspell // internal section name, shared with Python
	} {
		if len(section.suites) == 0 && len(section.closed) == 0 {
			continue
		}
		lines = append(lines, "── "+tr.T("msg.services_etat.th_section_"+section.name))
		for _, suite := range section.suites {
			context := screenJoin([]string{textValue(suite.ToDo), textValue(suite.Ticket), suite.RetryLocal})
			lines = append(lines, screenedMessageLine(suite.MessageID, textValue(suite.Title), context, tr))
			lines = append(lines, "     → "+suite.Next)
		}
		for _, entry := range section.closed {
			context := screenJoin([]string{"", textValue(entry.Ticket), entry.ReceivedLocal})
			lines = append(lines, screenedMessageLine(entry.MessageID, textValue(entry.Title), context, tr))
			lines = append(lines, "     → "+entry.Next)
		}
	}
	if result.Deferred != nil {
		lines = append(lines, "── "+tr.T("msg.services_etat.th_section_qualification_differee")) //nolint:misspell // message key, shared with Python
		names := []string{}
		for _, contact := range result.Deferred.Contacts {
			names = append(names, contact.Name)
		}
		for _, subject := range result.Deferred.Subjects {
			names = append(names, subject.Name)
		}
		lines = append(lines, "   "+strings.Join(names, ", "))
		for _, command := range result.Deferred.NextCommands {
			lines = append(lines, "     → "+command)
		}
	}
	return lines
}

// toHandleScreenLine is one conversation line of the screen.
func toHandleScreenLine(entry store.ToHandleConversation, section string, native nativeRead, nowISO string) string {
	tr := native.rt.tr
	note := ""
	switch {
	case len(entry.ToValidate) > 0:
		parts := make([]string, len(entry.ToValidate))
		for i, id := range entry.ToValidate {
			parts[i] = fmt.Sprintf("#%d", id)
		}
		note = tr.T("msg.services_etat.th_to_validate", core.StringParam("ids", strings.Join(parts, ", "))) //nolint:misspell // message key, shared with Python
	case entry.FirstContact:
		note = tr.T("msg.services_etat.th_unknown_sender") //nolint:misspell // message key, shared with Python
	case section != "a_traiter": //nolint:misspell // internal section name, shared with Python
		note = entry.Cause
	}
	if section == "a_confirmer" && entry.CoveredBy != nil { //nolint:misspell // internal section name, shared with Python
		note = fmt.Sprintf("%s #%d", note, *entry.CoveredBy)
	}
	if len(entry.ToConfirm) > 0 {
		more := tr.T("msg.services_etat.th_plus_to_confirm", core.IntParam("n", int64(len(entry.ToConfirm)))) //nolint:misspell // message key, shared with Python
		if note != "" {
			note += " · " + more
		} else {
			note = more
		}
	}
	if entry.SourceUnread != nil {
		key := "msg.services_etat.th_source_read"
		if *entry.SourceUnread {
			key = "msg.services_etat.th_source_unread"
		}
		mark := tr.T(key) //nolint:misspell // message key, shared with Python
		if note != "" {
			note += " · " + mark
		} else {
			note = mark
		}
	}
	if len(entry.TakenBy) > 0 {
		taken := tr.T("msg.services_etat.th_taken_by", core.StringParam("agents", strings.Join(entry.TakenBy, ", "))) //nolint:misspell // message key, shared with Python
		if note != "" {
			note += " · " + taken
		} else {
			note = taken
		}
	}
	mark := " "
	if entry.Urgency == "immediate" {
		mark = "!"
	}
	conversation := int64(0)
	if entry.Conversation != nil {
		conversation = *entry.Conversation
	}
	return fmt.Sprintf(" %s #%-6d %s %s %s %s  %s",
		mark, conversation, screenCell(textValue(entry.Title), 28),
		screenCell(typeCourtText(entry.ChannelType, tr), 7),
		screenCell(agoText(textValue(entry.LastReceived), nowISO, tr), 12),
		screenCell(tr.T("msg.services_etat.th_msgs", core.IntParam("n", int64(entry.Messages))), 10), //nolint:misspell // message key and parameter, shared with Python
		note)
}

// screenedMessageLine is the `th_message` line of the suites and closed sections.
func screenedMessageLine(id int64, title, rest string, tr *core.Translator) string {
	titleLine := tr.T("msg.services_etat.th_message",
		core.IntParam("id", id), core.StringParam("titre", strings.TrimSpace(screenCell(title, 28)))) //nolint:misspell // message key and parameters, shared with Python
	return fmt.Sprintf("   %s · %s", titleLine, rest)
}

// awaitingScreen is `_texte_attente`.
func awaitingScreen(result store.ToHandleAwaitingResult, native nativeRead) []string {
	tr := native.rt.tr
	nowISO := core.ToUTCISO(native.now)
	lines := []string{
		tr.T("msg.services_etat.th_awaiting_summary",
			core.IntParam("n", int64(result.Total)), core.StringParam("depuis", result.SinceLocal)), //nolint:misspell // message key and parameters, shared with Python
		fmt.Sprintf("%s %s %s %s %s",
			screenCell(tr.T("msg.services_etat.th_col_conversation"), 36), //nolint:misspell // message key, shared with Python
			screenCell(tr.T("msg.services_etat.th_col_type"), 7),          //nolint:misspell // message key, shared with Python
			screenCell(tr.T("msg.services_etat.th_col_last_word"), 18),    //nolint:misspell // message key, shared with Python
			screenCell(tr.T("msg.services_etat.th_col_since"), 12),        //nolint:misspell // message key, shared with Python
			tr.T("msg.services_etat.th_col_reminder")),                    //nolint:misspell // message key, shared with Python
	}
	for _, entry := range result.Entries {
		who := tr.T("msg.services_etat.th_word_" + entry.LastWord) //nolint:misspell // message key, shared with Python
		if entry.LastWord == "assistant" && entry.Mode != nil {
			who = fmt.Sprintf("%s (%s)", who, *entry.Mode)
		}
		lastLocal := localTextValue(entry.LastAt, native.rt.loc)
		lines = append(lines, fmt.Sprintf("%s %s %s %s %s",
			screenCell(fmt.Sprintf("#%d %s", entry.Conversation, textValue(entry.Title)), 36),
			screenCell(typeCourtText(entry.ChannelType, tr), 7),
			screenCell(who, 18),
			screenCell(agoText(lastLocal.Text, nowISO, tr), 12),
			deadlineText(entry.WorkingDays, tr)))
	}
	if len(result.Cases) > 0 {
		lines = append(lines, "── "+tr.T("msg.services_etat.th_section_dossiers_tiers")) //nolint:misspell // message key, shared with Python
		for _, entry := range result.Cases {
			lines = append(lines, fmt.Sprintf("   #%-6d %s %s · %s",
				entry.CaseID, screenCell(entry.Title, 28), entry.CaseState, deadlineText(entry.WorkingDays, tr)))
		}
	}
	return lines
}

// textValue is a nullable text, "" when absent.
func textValue(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// screenCell is `_cellule`: a text cut to width with an ellipsis, left-aligned, "-" when empty.
func screenCell(text string, width int) string {
	if text == "" {
		text = "-"
	}
	runes := []rune(text)
	if len(runes) > width {
		return string(runes[:width-1]) + "…"
	}
	return text + strings.Repeat(" ", width-len(runes))
}

// typeCourtText is `_type_court`: the short channel type label.
func typeCourtText(channelType string, tr *core.Translator) string {
	switch channelType {
	case "conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", "agenda": //nolint:misspell // stored channel types, shared with Python
		return tr.T("msg.services_etat.th_type_" + channelType)
	}
	if channelType == "" {
		return "-"
	}
	return channelType
}

// agoText is `_quand`: how long ago a local time was.
func agoText(localISO, nowISO string, tr *core.Translator) string {
	if localISO == "" {
		return "-"
	}
	unit, n, err := core.ElapsedParts(localISO, nowISO)
	if err != nil {
		return "-"
	}
	return tr.T("msg.services_etat.th_ago_"+unit, core.IntParam("n", int64(n))) //nolint:misspell // message key, shared with Python
}

// deadlineText is `_echeance_texte`.
func deadlineText(days *int, tr *core.Translator) string {
	if days == nil {
		return "—"
	}
	if *days < 0 {
		return tr.T("msg.services_etat.th_overdue", core.IntParam("n", int64(-*days))) //nolint:misspell // message key, shared with Python
	}
	return tr.T("msg.services_etat.th_due", core.IntParam("n", int64(*days))) //nolint:misspell // message key, shared with Python
}

// screenJoin joins the non-empty parts with " · "..
func screenJoin(parts []string) string {
	kept := []string{}
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " · ")
}
