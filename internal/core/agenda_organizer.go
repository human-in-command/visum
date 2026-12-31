package core

import (
	"slices"
	"strings"
)

func OrganizerAddress(mail string) string {
	if !strings.Contains(mail, "@") {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(mail))
}

func OrganizerUnknown(ownerOrganizes bool, personID *int64, mail string) bool {
	return !ownerOrganizes && personID == nil && OrganizerAddress(mail) == ""
}

func HoldUnknownOrganizer(mode SendMode, operation string, unknown bool, tr *Translator) SendMode {
	if mode.Send != SendAuto || operation != CalendarReply || !unknown {
		return mode
	}
	mode.Explanation = append(slices.Clone(mode.Explanation), tr.T("agenda.mode_organisateur_inconnu")) //nolint:misspell // internal message key
	mode.Send = SendProposal
	return mode
}
