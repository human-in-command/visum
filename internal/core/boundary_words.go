package core

import (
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
