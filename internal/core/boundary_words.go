package core

import (
	"cmp"
	"strconv"
	"strings"
)

var (
	StoredLinkTypes   = []string{"chemin", "fil", "depot", "compte_rendu"}
	StoredRoles       = []string{InviteeRequired, InviteeOptional, "ressource", "organisateur"} //nolint:misspell // stored role names, shared with Python
	StoredIdentities  = []string{identityAccount, "application_id", identityMail, identityPhone, identityMessaging}
	StoredStops       = []string{RefetchStop429, RefetchStopErrors, RefetchStopBudget}
	StoredFusionWords = []string{"reporter", "fermer", "ignorer"}
	LearningStates    = []string{LearningStateIssued, LearningStatePostponed, LearningStateIgnored}
)

var AttendeeLabelWords = map[string]string{"direction": "leadership", "externe": "external", "client": "client"} //nolint:misspell // stored categories, shared with Python

var StoredScheduleFields = map[string]string{"debut": "start", "fin": "end", "montre_comme": "shown_as", "journee": "day"} //nolint:misspell // stored field names, shared with Python

var linkObjectNames = map[string]string{
	"envoi": "send", "evenement": "event", "journal": "log", "note": "note", "preflight": "preflight", //nolint:misspell // stored table names, shared with Python
	"proposition": "proposal", "rule": "rule", "style_titulaire": "style", //nolint:misspell // stored table names, shared with Python
}

func AgendaDefaultTopic(operation string) string {
	return "calendar: " + cmp.Or(agendaTopicOperations[operation], operation)
}

func PublicTopicText(text string) string {
	if operation, found := strings.CutPrefix(text, "agenda : "); found && agendaTopicOperations[operation] != "" {
		return AgendaDefaultTopic(operation)
	}
	return text
}

var agendaTopicOperations = map[string]string{
	CalendarReply: "reply", CalendarCreate: "create", CalendarModify: "modify", CalendarDelete: "delete", CalendarMeeting: "meeting",
}

var qualificationWords = map[string]string{
	QualificationFieldTrust: "trust", QualificationFieldTone: "tone", QualificationFieldRole: "role_link",
	toneFormal: "formal_address", toneInformal: "informal_address", linkFamily: "family",
}

func PublicQualificationWord(word string) string {
	if public, ok := qualificationWords[word]; ok {
		return public
	}
	return word
}

func PublicAttendeeLabels(labels []string) []string {
	out := make([]string, len(labels))
	for i, label := range labels {
		out[i] = label
		if public, ok := AttendeeLabelWords[label]; ok {
			out[i] = public
		}
	}
	return out
}

func PublicObjectRef(ref string) string {
	table, rest, found := strings.Cut(ref, ":")
	id, err := strconv.ParseInt(rest, 10, 64)
	if !found || err != nil {
		return ref
	}
	if public, ok := linkObjectNames[table]; ok {
		table = public
	}
	return ScopeRef(table, id)
}
