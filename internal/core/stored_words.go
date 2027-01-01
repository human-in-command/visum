package core

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func StateWord(stored string) string {
	if english, ok := nameTables[CategoryValues][stored]; ok {
		return english
	}
	return stored
}

func FieldWord(column string) string {
	if english, ok := nameTables[CategoryKeys][column]; ok {
		return english
	}
	return column
}

func CaseStateReason(first bool, reason string) string {
	if first && reason == "ouverture" { //nolint:misspell // stored reason
		return "opening"
	}
	return reason
}

func MessageStateReason(first bool, status, by, reason string) string {
	if !first || status != "nouveau" || by != "code" { //nolint:misspell // stored status
		return reason
	}
	switch reason {
	case "collecte": //nolint:misspell // stored reason
		return "collect"
	case "collecte (agenda)": //nolint:misspell // stored reason
		return "collect (calendar)"
	}
	return reason
}

var storedSendReason = regexp.MustCompile(`^envoi #([0-9]+)$`)

func StoredSendReason(reason string) (int64, bool) {
	found := storedSendReason.FindStringSubmatch(reason)
	if found == nil {
		return 0, false
	}
	id, err := strconv.ParseInt(found[1], 10, 64)
	return id, err == nil
}

func SendReason(sendID int64) string { return "send #" + strconv.FormatInt(sendID, 10) }

func RuleAttachmentWords(line string) string {
	const axis = "conversation_type: "
	parts := strings.Split(line, "; ")
	for i, part := range parts {
		list, ok := strings.CutPrefix(part, axis)
		if !ok {
			continue
		}
		names := strings.Split(list, ", ")
		for j, name := range names {
			if slices.Contains(StyleChannelTypes, name) {
				names[j] = StateWord(name)
			}
		}
		parts[i] = axis + strings.Join(names, ", ")
	}
	return strings.Join(parts, "; ")
}

var styleCodedColumns = []string{
	"statut", "source", "confiance", "tutoiement", "registre", "longueur", "emojis", "canal_type", //nolint:misspell // stored columns
}

func StyleHistoryWord(column string, value *string) *string {
	if value == nil || !slices.Contains(styleCodedColumns, column) {
		return value
	}
	english := StateWord(*value)
	return &english
}
