package core

import (
	"slices"
	"strconv"
	"strings"
)

func NamesInFull(ref, slug string, names []string) bool {
	ref = strings.TrimSpace(ref)
	if _, err := strconv.ParseInt(ref, 10, 64); err == nil || ref == slug || strings.Contains(ref, "@") {
		return true
	}
	asked := sortedNameWords(ref)
	return asked != "" && slices.ContainsFunc(names, func(name string) bool { return sortedNameWords(name) == asked })
}

func sortedNameWords(text string) string {
	words := NameWords(text)
	if len(words) == 0 {
		words = strings.Fields(NormalizeName(text))
	}
	slices.Sort(words)
	return strings.Join(words, " ")
}

func HoldPartialInvitees(mode SendMode, partial []MailRecipientDetail, tr *Translator) SendMode {
	if mode.Send != SendAuto || len(partial) == 0 {
		return mode
	}
	mode.Explanation = slices.Clone(mode.Explanation)
	for _, person := range partial {
		mode.Explanation = append(mode.Explanation, tr.T("agenda.mode_nom_partiel", //nolint:misspell // internal message key
			IntParam("id", *person.PersonID), StringParam("nom", person.Name)))
	}
	mode.Send = SendProposal
	return mode
}
