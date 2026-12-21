// The answer and the screen of `brief --about` (`vue` and `texte` of assistant/services_propos.py): the
// keys in the order of the reference, translated at the boundary, and the text screen.
package main

import (
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// briefAboutMessageObject is one message of the view.
func briefAboutMessageObject(message store.AboutMessage) core.OrderedObject {
	return core.NewOrderedObject(
		fld("id", core.IntValue(message.ID)),
		fld("auteur", core.StringValue(message.Author)),   //nolint:misspell // internal key, translated at the boundary
		fld("le", core.StringValue(message.AtLocal)),      //nolint:misspell // internal key, translated at the boundary
		fld("extrait", core.StringValue(message.Excerpt)), //nolint:misspell // internal key, translated at the boundary
	)
}

// briefAboutValue is the answer of `brief --about`, every key in the order of the reference.
func briefAboutValue(result store.AboutResult, wholeStore bool, native nativeRead) core.Value {
	obj := core.NewOrderedObject(
		fld("vue", core.StringValue("about")),          //nolint:misspell // internal key, translated at the boundary
		fld("sujet", core.StringValue(result.Subject)), //nolint:misspell // internal key, translated at the boundary
	)
	if result.Found {
		briefAboutSetPeople(&obj, result)
	}
	if result.Person != nil {
		obj.Set("personne", briefAboutCard(*result.Person)) //nolint:misspell // internal key, translated at the boundary
	}
	discussions := make([]core.Value, len(result.Discussions))
	for i, discussion := range result.Discussions {
		discussions[i] = briefAboutDiscussionValue(discussion)
	}
	obj.Set("discussions", core.ListValue(discussions))
	setOptionalText(&obj, "discussions_autres", result.MoreDiscussions) //nolint:misspell // internal key, translated at the boundary
	briefAboutSetLists(&obj, result)
	if !result.Found {
		briefAboutSetPeople(&obj, result)
	}
	obj.Set("consigne", core.StringValue(briefAboutInstruction(result, wholeStore, native))) //nolint:misspell // internal key, translated at the boundary
	if len(result.CloseNames) > 0 {
		obj.Set("noms_proches", strListValue(result.CloseNames)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(result.Nearby) > 0 {
		nearby := make([]core.Value, len(result.Nearby))
		for i, near := range result.Nearby {
			line := briefAboutMessageObject(near.AboutMessage)
			line.Set("titre", nullableTextValue(near.Title)) //nolint:misspell // internal key, translated at the boundary
			line.Set("conversation", core.IntValue(near.Conversation))
			nearby[i] = core.ObjectValue(line)
		}
		obj.Set("proches", core.ListValue(nearby)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// setOptionalText sets a key when the text stands.
func setOptionalText(obj *core.OrderedObject, key string, text *string) {
	if text != nil {
		obj.Set(key, core.StringValue(*text))
	}
}

// briefAboutSetPeople sets the people the subject may be, when there are some.
func briefAboutSetPeople(obj *core.OrderedObject, result store.AboutResult) {
	if len(result.People) == 0 {
		return
	}
	people := make([]core.Value, len(result.People))
	for i, person := range result.People {
		people[i] = objectOf(fld("id", core.IntValue(person.ID)), fld("nom", core.StringValue(person.Name))) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("personnes", core.ListValue(people)) //nolint:misspell // internal key, translated at the boundary
}

// briefAboutSetLists sets the automated senders, the meetings, the traces and the rules.
func briefAboutSetLists(obj *core.OrderedObject, result store.AboutResult) {
	if len(result.Automated) > 0 {
		values := make([]core.Value, len(result.Automated))
		for i, sender := range result.Automated {
			values[i] = objectOf(
				fld("auteur", core.StringValue(sender.Author)), //nolint:misspell // internal key, translated at the boundary
				fld("messages", core.IntValue(int64(sender.Messages))),
				fld("dernier", core.IntValue(sender.Last)), //nolint:misspell // internal key, translated at the boundary
			)
		}
		obj.Set("automatiques", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	setOptionalText(obj, "automatiques_autres", result.MoreAutomated) //nolint:misspell // internal key, translated at the boundary
	if len(result.Meetings) > 0 {
		values := make([]core.Value, len(result.Meetings))
		for i, meeting := range result.Meetings {
			values[i] = briefAboutMeetingValue(meeting)
		}
		obj.Set("reunions", core.ListValue(values)) //nolint:misspell // internal key, translated at the boundary
	}
	setOptionalText(obj, "reunions_autres", result.MoreMeetings) //nolint:misspell // internal key, translated at the boundary
	if len(result.Traces) > 0 {
		values := make([]core.Value, len(result.Traces))
		for i, trace := range result.Traces {
			item := core.NewOrderedObject(
				fld("type", core.StringValue(trace.Type)),
				fld("id", core.IntValue(trace.ID)),
				fld("le", nullableTextValue(trace.AtLocal)),     //nolint:misspell // internal key, translated at the boundary
				fld("extrait", core.StringValue(trace.Excerpt)), //nolint:misspell // internal key, translated at the boundary
			)
			if trace.State != nil {
				item.Set("etat", core.StringValue(*trace.State)) //nolint:misspell // internal key, translated at the boundary
			}
			values[i] = core.ObjectValue(item)
		}
		obj.Set("traces", core.ListValue(values))
	}
	setOptionalText(obj, "traces_autres", result.MoreTraces) //nolint:misspell // internal key, translated at the boundary
	if len(result.Rules) > 0 {
		obj.Set("regles", briefRulesValue(result.Rules)) //nolint:misspell // internal key, translated at the boundary
	}
	setOptionalText(obj, "regles_autres", result.MoreRules) //nolint:misspell // internal key, translated at the boundary
}

// briefAboutCard is the one person the subject names (`_fiche`).
func briefAboutCard(card store.AboutCard) core.Value {
	obj := core.NewOrderedObject(fld("id", core.IntValue(card.ID)), fld("nom", core.StringValue(card.Name))) //nolint:misspell // internal key, translated at the boundary
	if card.Function != "" {
		obj.Set("fonction", core.StringValue(card.Function)) //nolint:misspell // internal key, translated at the boundary
	}
	if card.Organization != "" {
		obj.Set("organisation", core.StringValue(card.Organization)) //nolint:misspell // internal key, translated at the boundary
	}
	if card.SaidByOwner != "" {
		obj.Set("dit_par_titulaire", core.StringValue(card.SaidByOwner)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// briefAboutDiscussionValue is one conversation shown (`_discussion`).
func briefAboutDiscussionValue(discussion store.AboutDiscussion) core.Value {
	obj := core.NewOrderedObject(
		fld("conversation", core.IntValue(discussion.Conversation)),
		fld("titre", nullableTextValue(discussion.Title)), //nolint:misspell // internal key, translated at the boundary
	)
	if discussion.Space != "" {
		obj.Set("espace", core.StringValue(discussion.Space)) //nolint:misspell // internal key, translated at the boundary
	}
	if discussion.State != "" {
		obj.Set("etat", core.StringValue(discussion.State)) //nolint:misspell // internal key, translated at the boundary
	}
	if discussion.Uncertain {
		obj.Set("incertain", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
	}
	obj.Set("dernier_mot", core.StringValue(discussion.LastWord)) //nolint:misspell // internal key, translated at the boundary
	messages := make([]core.Value, len(discussion.Messages))
	for i, message := range discussion.Messages {
		messages[i] = core.ObjectValue(briefAboutMessageObject(message))
	}
	obj.Set("messages", core.ListValue(messages))
	if discussion.ToDo != nil {
		obj.Set("a_faire", core.StringValue(*discussion.ToDo)) //nolint:misspell // internal key, translated at the boundary
	}
	if discussion.Ticket != nil {
		obj.Set("ticket", core.StringValue(*discussion.Ticket))
	}
	if discussion.Passage != nil {
		obj.Set("passage", core.ObjectValue(briefAboutMessageObject(*discussion.Passage)))
	}
	return core.ObjectValue(obj)
}

// briefAboutMeetingValue is one meeting of the view (`_reunions`).
func briefAboutMeetingValue(meeting store.AboutMeeting) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(meeting.ID)),
		fld("sujet", nullableTextValue(meeting.Subject)),          //nolint:misspell // internal key, translated at the boundary
		fld("debut_paris", nullableTextValue(meeting.StartLocal)), //nolint:misspell // internal key, translated at the boundary
		fld("annule", core.BoolValue(meeting.Cancelled)),          //nolint:misspell // internal key, translated at the boundary
	)
	if decision := meeting.Decision; decision != nil {
		item := core.NewOrderedObject(
			fld("decision", core.StringValue(decision.Decision)),
			fld("libelle", core.StringValue(decision.Label)), //nolint:misspell // internal key, translated at the boundary
			fld("source", core.StringValue(decision.Source)),
		)
		if decision.Reason != nil {
			item.Set("raison", core.StringValue(*decision.Reason)) //nolint:misspell // internal key, translated at the boundary
		}
		obj.Set("decision", core.ObjectValue(item))
	}
	return core.ObjectValue(obj)
}

// briefAboutScreen is `texte` of the about view.
func briefAboutScreen(result store.AboutResult, wholeStore bool, native nativeRead) []string {
	tr := native.rt.tr
	lines := []string{briefAboutInstruction(result, wholeStore, native)}
	if len(result.CloseNames) > 0 {
		lines = append(lines, tr.M("msg.services_vues.look_alike", core.StringParam("noms", strings.Join(result.CloseNames, ", ")))) //nolint:misspell // internal message key and param name
	}
	nearby := make([]string, len(result.Nearby))
	for i, near := range result.Nearby {
		title := "-"
		if near.Title != nil && *near.Title != "" {
			title = *near.Title
		}
		nearby[i] = fmt.Sprintf("   %s : #%d %s, %s : %s", title, near.ID, near.Author, briefCourt(near.AtLocal),
			core.FirstWords(near.Excerpt, core.ViewOwnerWords))
	}
	lines = briefScreenSection(lines, "proches", nearby, nil, tr) //nolint:misspell // internal section name, shared with Python
	if card := result.Person; card != nil {
		parts := []string{}
		for _, part := range []string{card.Name, card.Function, card.Organization, card.SaidByOwner} {
			if part != "" {
				parts = append(parts, part)
			}
		}
		lines = append(lines, strings.Join(parts, " · "))
	}
	people := make([]string, len(result.People))
	for i, person := range result.People {
		people[i] = fmt.Sprintf("   %s · person:%d", person.Name, person.ID)
	}
	lines = briefScreenSection(lines, "personnes", people, nil, tr) //nolint:misspell // internal section name, shared with Python
	screen := []string{}
	for _, discussion := range result.Discussions {
		screen = append(screen, briefAboutDiscussionLines(discussion, tr)...)
	}
	lines = briefScreenSection(lines, "discussions", screen, result.MoreDiscussions, tr) //nolint:misspell // internal section name, shared with Python
	return briefAboutScreenRest(lines, result, tr)
}

// briefAboutDiscussionLines is one conversation of the screen.
func briefAboutDiscussionLines(discussion store.AboutDiscussion, tr *core.Translator) []string {
	notes := []string{}
	if discussion.Space != "" {
		notes = append(notes, discussion.Space)
	}
	if discussion.State != "" {
		notes = append(notes, tr.Value(discussion.State))
	}
	if discussion.Uncertain {
		notes = append(notes, tr.M("msg.services_vues.uncertain"))
	}
	notes = append(notes, tr.M("msg.services_vues.conversation", core.IntParam("id", discussion.Conversation))) //nolint:misspell // internal message key and param name
	title := "-"
	if discussion.Title != nil && *discussion.Title != "" {
		title = *discussion.Title
	}
	lines := []string{"   " + strings.Join(append([]string{title}, notes...), " · ")}
	shown := discussion.Messages
	if discussion.Passage != nil {
		lines = append(lines, fmt.Sprintf("     %s #%d %s, %s : %s", tr.M("msg.services_vues.found"),
			discussion.Passage.ID, discussion.Passage.Author, briefCourt(discussion.Passage.AtLocal), discussion.Passage.Excerpt))
	}
	for _, message := range shown {
		lines = append(lines, fmt.Sprintf("     #%d %s, %s : %s", message.ID, message.Author, briefCourt(message.AtLocal), message.Excerpt))
	}
	follow := []string{}
	for _, part := range []*string{discussion.ToDo, discussion.Ticket} {
		if part != nil && *part != "" {
			follow = append(follow, *part)
		}
	}
	if len(follow) > 0 {
		lines = append(lines, "     → "+strings.Join(follow, " · "))
	}
	return lines
}

// briefAboutScreenRest is the automated senders, the meetings, the traces and the rules of the screen.
func briefAboutScreenRest(lines []string, result store.AboutResult, tr *core.Translator) []string {
	if len(result.Automated) > 0 {
		who := make([]string, len(result.Automated))
		for i, sender := range result.Automated {
			who[i] = fmt.Sprintf("%s (%d, #%d)", sender.Author, sender.Messages, sender.Last)
		}
		text := strings.Join(who, ", ")
		if result.MoreAutomated != nil {
			text += " " + *result.MoreAutomated
		}
		lines = append(lines, "── "+tr.M("msg.services_vues.automated", core.StringParam("qui", text))) //nolint:misspell // internal message key and param name
	}
	meetings := make([]string, len(result.Meetings))
	for i, meeting := range result.Meetings {
		parts := []string{orDash(textValue(meeting.Subject))}
		if meeting.Cancelled {
			parts = append(parts, tr.M("msg.services_vues.cancelled"))
		}
		if meeting.Decision != nil {
			parts = append(parts, briefDecisionText(meeting.Decision.Label, meeting.Decision.Reason, meeting.Decision.Source, tr))
		}
		parts = append(parts, tr.M("msg.services_vues.meeting", core.IntParam("id", meeting.ID))) //nolint:misspell // internal message key and param name
		meetings[i] = fmt.Sprintf("   %s · %s", briefCourtPtr(meeting.StartLocal), strings.Join(parts, " · "))
	}
	lines = briefScreenSection(lines, "reunions", meetings, result.MoreMeetings, tr) //nolint:misspell // internal section name, shared with Python
	traces := make([]string, len(result.Traces))
	for i, trace := range result.Traces {
		state, at := "", ""
		if trace.State != nil && *trace.State != "" {
			state = " (" + tr.Value(*trace.State) + ")"
		}
		if trace.AtLocal != nil && *trace.AtLocal != "" {
			at = ", " + briefCourt(*trace.AtLocal)
		}
		traces[i] = fmt.Sprintf("   %s %d%s%s : %s", tr.Name(core.CategoryKeys, trace.Type), trace.ID, state, at, trace.Excerpt)
	}
	lines = briefScreenSection(lines, "traces", traces, result.MoreTraces, tr) //nolint:misspell // internal section name, shared with Python
	rules := make([]string, len(result.Rules))
	for i, rule := range result.Rules {
		rules[i] = fmt.Sprintf("   #%d %s", rule.ID, rule.Text)
	}
	return briefScreenSection(lines, "regles", rules, result.MoreRules, tr) //nolint:misspell // internal section name, shared with Python
}
