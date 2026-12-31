package core

import (
	"regexp"
	"strings"
)

const NeutralMailTitle = "Mail conversation"

var reSubjectPrefix = regexp.MustCompile(`(?i)^\s*(?:(?:re|fwd|fw|tr|aw|sv)\s*:\s*)+`)

func NormalizeSubject(subject string) string {
	stripped := reSubjectPrefix.ReplaceAllString(subject, "")
	return strings.Join(strings.Fields(strings.ToLower(stripped)), " ")
}

func ShownMailTitle(title string, readable []string) string {
	wanted, oldest := NormalizeSubject(title), ""
	for _, subject := range readable {
		normalized := NormalizeSubject(subject)
		if normalized == wanted {
			return title
		}
		if oldest == "" && normalized != "" {
			oldest = subject
		}
	}
	if oldest != "" {
		return oldest
	}
	return NeutralMailTitle
}
