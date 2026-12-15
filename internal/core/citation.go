// The quoted end of a mail, left out of a reading when it is certain (ported from
// `assistant/noyau/citation.py`), pure: a sure header mark, and a proof — all that follows, down to
// the last word, is word for word an earlier mail of the same conversation. An answer written inside
// the quote, an added word, sign, link or image, a cut quote: the texts differ, and nothing is left
// out. A forward is never cut.

package core

import (
	"regexp"
	"strings"
	"unicode"
)

// CitationMaxHeaderTries is how many "From:" headers are tried before giving up (`MAX_DE`).
const CitationMaxHeaderTries = 20

// citationMinCutWords is the words a quote cut short at collection must hold to prove anything.
const citationMinCutWords = 20

var (
	citationFromPattern    = regexp.MustCompile(`(?i)\b(?:de|from)[ \t ]*:`)
	citationImagePattern   = regexp.MustCompile(`(?i)\[image[^\]]*\]`)
	citationLinkPattern    = regexp.MustCompile(`(?i)<?(?:https?://|mailto:)\S+`)
	citationForwardPattern = regexp.MustCompile(`(?i)(?:^|:)\s*(?:tr|fw|fwd|wg|transf\w*)\s*:`)
	citationPrefixPattern  = regexp.MustCompile(`(?i)^\s*(?:(?:re|ré|réf|aw)\s*:\s*)+`) //nolint:misspell // subject prefixes, shared with Python
)

// The header fields that must follow, in order, each within so many characters (`_SUITE`).
var citationHeaderSuite = []struct {
	pattern *regexp.Regexp
	span    int
}{
	{regexp.MustCompile(`(?i)\b(?:envoyé|sent|date)[ \t ]*:`), 300}, //nolint:misspell // header words, shared with Python
	{regexp.MustCompile(`(?i)\b(?:à|to)[ \t ]*:`), 200},             //nolint:misspell // header words, shared with Python
	{regexp.MustCompile(`(?i)\b(?:objet|subject|sujet)[ \t ]*:`), 4000},
}

// CitationWords is what is compared: the words, and every sign that could be an answer ("?", "!",
// an emoji); a link or an image counts as one token, whatever its address.
func CitationWords(text string) []string {
	t := citationImagePattern.ReplaceAllString(text, " \ue000 ")
	t = citationLinkPattern.ReplaceAllString(t, " \ue001 ")
	out := []string{}
	current := []rune{}
	flush := func() {
		if len(current) > 0 {
			out = append(out, string(current))
			current = current[:0]
		}
	}
	for _, r := range t {
		lower := unicode.ToLower(r)
		if unicode.IsLetter(lower) || unicode.IsNumber(lower) {
			current = append(current, lower)
			continue
		}
		flush()
		if lower == '?' || lower == '!' || lower == '\ue000' || lower == '\ue001' ||
			unicode.In(lower, unicode.So, unicode.Sc) {
			out = append(out, string(lower))
		}
	}
	flush()
	return out
}

// IsForwardSubject reports whether a subject is a forward (never cut).
func IsForwardSubject(subject string) bool {
	return citationForwardPattern.MatchString(subject)
}

// byteLimitAt is the byte offset of the rune at start+maxRunes (or the end of text).
func byteLimitAt(text string, start, maxRunes int) int {
	n := 0
	for i := range text {
		if i < start {
			continue
		}
		if n == maxRunes {
			return i
		}
		n++
	}
	return len(text)
}

// QuotedHeader is (start, end) of the first complete header, the end just after "Subject:", or false.
func QuotedHeader(text string) (int, int, bool) {
	candidates := citationFromPattern.FindAllStringIndex(text, -1)
	for n, loc := range candidates {
		if n == CitationMaxHeaderTries {
			return 0, 0, false
		}
		fin := loc[1]
		complete := true
		for _, step := range citationHeaderSuite {
			end := byteLimitAt(text, fin, step.span)
			m := step.pattern.FindStringIndex(text[fin:end])
			if m == nil {
				complete = false
				break
			}
			fin += m[1]
		}
		if complete {
			return loc[0], fin, true
		}
	}
	return 0, 0, false
}

// sameWords reports whether two word lists are equal.
func sameWords(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// afterHeaderWords are the words after the header: the subject line taken off, or the subject itself
// when the text has no lines (the candidates a quote may repeat).
func afterHeaderWords(text string, fin int, quotedSubject string) [][]string {
	rest := ""
	if cut := strings.IndexByte(text[fin:], '\n'); cut >= 0 {
		rest = text[fin+cut+1:]
	}
	out := [][]string{CitationWords(rest)}
	whole := CitationWords(text[fin:])
	bare := CitationWords(citationPrefixPattern.ReplaceAllString(quotedSubject, ""))
	for _, candidate := range [][]string{
		CitationWords(quotedSubject), bare, append([]string{"re"}, bare...), append([]string{"ré"}, bare...), //nolint:misspell // subject words, shared with Python
	} {
		if len(whole) >= len(candidate) && sameWords(whole[:len(candidate)], candidate) {
			out = append(out, whole[len(candidate):])
		}
	}
	return out
}

// cutStartOf reports whether short is the beginning of whole, its last word perhaps cut.
func cutStartOf(short, whole []string) bool {
	n := len(short) - 1
	return citationMinCutWords <= n && n < len(whole) && sameWords(short[:n], whole[:n]) &&
		strings.HasPrefix(whole[n], short[n])
}

// QuotedPrecedent is an earlier mail of the same conversation a quote may repeat.
type QuotedPrecedent struct {
	ID      int64
	Subject string
	Body    string
}

// FindQuoted is (where the quote starts in text, the id of the mail it repeats), or false: show
// everything. cut says the text was cut short at collection, so the beginning of the earlier mail
// is the proof.
func FindQuoted(text, subject string, precedents []QuotedPrecedent, cut bool) (int, int64, bool) {
	if text == "" || len(precedents) == 0 || IsForwardSubject(subject) {
		return 0, 0, false
	}
	start, fin, ok := QuotedHeader(text)
	if !ok || len(CitationWords(text[:start])) == 0 {
		return 0, 0, false
	}
	for _, p := range precedents {
		expected := CitationWords(p.Body)
		if len(expected) == 0 {
			continue
		}
		cited := afterHeaderWords(text, fin, p.Subject)
		match := false
		for _, c := range cited {
			if sameWords(c, expected) {
				match = true
			}
		}
		if !match && cut {
			for _, c := range cited {
				if cutStartOf(c, expected) {
					match = true
				}
			}
		}
		if match {
			return start, p.ID, true
		}
	}
	return 0, 0, false
}
