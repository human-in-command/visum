// Body comparison of a stored text with its reread at the source (ported from `meme_corps` and
// `_a_plat` of `assistant/noyau/texte.py`): a body stored flat (no line breaks, written before the
// conversion kept lines and bullets) is compared against the flat form of the reread text, so an
// old message does not look "modified" because only its storage format changed; a plain-text body
// kept its dashes, so the flat form without the bullets removed is also accepted. Pure.

package core

import (
	"regexp"
	"strings"
)

// bulletHeaderPattern is the dash that heads a line of a stored flat body (`_RE_PUCE_EN_TETE`).
var bulletHeaderPattern = regexp.MustCompile(`(?m)^- `)

// SameBody is `meme_corps`: is the body reread at the source the one stored?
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

// flatBody is `_a_plat`: the bullets of a stored flat body removed, blanks folded into one.
func flatBody(text string) string {
	return flatWhitespace(bulletHeaderPattern.ReplaceAllString(text, ""))
}

// flatWhitespace is `re.sub(r"\s+", " ", text).strip()`: runs of blanks as one space, ends trimmed.
func flatWhitespace(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
