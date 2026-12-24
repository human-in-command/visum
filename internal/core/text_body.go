// Compare flat: an old stored body must not look "modified" when only its storage format changed.
// A plain-text body keeps its dashes, so its flat form without bullets is accepted too.

package core

import (
	"regexp"
	"strings"
)

var bulletHeaderPattern = regexp.MustCompile(`(?m)^- `)

func SameBody(stored, reread string) bool {
	if stored == reread {
		return true
	}
	if strings.Contains(stored, "\n") {
		return false
	}
	flat := flatWhitespace(stored)
	return flat == flatBody(reread) || flat == flatWhitespace(reread)
}

func flatBody(text string) string {
	return flatWhitespace(bulletHeaderPattern.ReplaceAllString(text, ""))
}

func flatWhitespace(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
