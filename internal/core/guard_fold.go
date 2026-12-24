// A fold that is too weak is a missed refusal, so these follow Python for every code point.

package core

import (
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const guardSpaceSet = "\t-\r\x1c-\x20\u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000"

const guardNotSpace = `[^` + guardSpaceSet + `]`

const guardWordSet = `\p{L}\p{N}_`

// Ignores case as Python's re.IGNORECASE does: i also matches U+0130 and U+0131, which (?i) leaves apart.
// The pattern must hold no letter i inside a class, a flag or an escape.
func ignoreCase(expr string) *regexp.Regexp {
	const everyI = `[iI\x{130}\x{131}]`
	return regexp.MustCompile(`(?i)` + strings.NewReplacer("i", everyI, "I", everyI).Replace(expr))
}

func parseFoldData(data string) map[rune]string {
	table := map[rune]string{}
	for _, group := range strings.Split(data, "\x1e") {
		sources, target, ok := strings.Cut(group, "\x1f")
		if !ok {
			continue
		}
		for _, source := range sources {
			table[source] = target
		}
	}
	return table
}

var (
	guardCaseFolds = sync.OnceValue(func() map[rune]string { return parseFoldData(guardCaseFoldData) })
	guardTermFolds = sync.OnceValue(func() map[rune]string { return parseFoldData(guardTermFoldData) })
)

func foldCase(text string) string {
	table := guardCaseFolds()
	var out strings.Builder
	out.Grow(len(text))
	for _, r := range text {
		if folded, ok := table[r]; ok {
			out.WriteString(folded)
			continue
		}
		out.WriteRune(unicode.ToLower(r))
	}
	return out.String()
}

// lowerText is Python's `str.lower`: the dotted capital I keeps its dot, so it never equals a plain i.
func lowerText(text string) string {
	return strings.ToLower(strings.ReplaceAll(text, "\u0130", "i\u0307"))
}

func foldKey(text string) string {
	return foldCase(strings.TrimFunc(text, searchSpace))
}

func isCombiningMark(r rune) bool {
	low, high := 0, len(guardCombiningRanges)
	for low < high {
		middle := (low + high) / 2
		bounds := guardCombiningRanges[middle]
		switch {
		case r < bounds[0]:
			high = middle
		case r > bounds[1]:
			low = middle + 1
		default:
			return true
		}
	}
	return false
}

const (
	hangulFirst     = 0xAC00
	hangulLast      = 0xD7A3
	hangulLead      = 0x1100
	hangulVowel     = 0x1161
	hangulTrail     = 0x11A7
	hangulVowels    = 21
	hangulTrails    = 28
	hangulSyllables = hangulVowels * hangulTrails
)

func FoldTerm(text string) string {
	table := guardTermFolds()
	var out strings.Builder
	out.Grow(len(text))
	for _, r := range text {
		if r < utf8.RuneSelf {
			out.WriteRune(unicode.ToLower(r))
			continue
		}
		if isCombiningMark(r) {
			continue
		}
		if r >= hangulFirst && r <= hangulLast {
			index := r - hangulFirst
			out.WriteRune(hangulLead + index/hangulSyllables)
			out.WriteRune(hangulVowel + (index%hangulSyllables)/hangulTrails)
			if trail := index % hangulTrails; trail != 0 {
				out.WriteRune(hangulTrail + trail)
			}
			continue
		}
		folded, ok := table[r]
		if !ok {
			lower := unicode.ToLower(r)
			if folded, ok = table[lower]; !ok {
				folded = string(lower)
			}
		}
		out.WriteString(folded)
	}
	return out.String()
}

func isGuardWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}

func wordRuneBefore(text string, at int) bool {
	r, size := utf8.DecodeLastRuneInString(text[:at])
	return size > 0 && isGuardWordRune(r)
}

func wordRuneAfter(text string, at int) bool {
	r, size := utf8.DecodeRuneInString(text[at:])
	return size > 0 && isGuardWordRune(r)
}

// An empty term is never held. A one-word term matches whole words only.
func containsFoldedTerm(foldedText, term string) bool {
	wanted := strings.TrimFunc(FoldTerm(term), searchSpace)
	if wanted == "" {
		return false
	}
	if strings.IndexFunc(wanted, func(r rune) bool { return !isGuardWordRune(r) }) >= 0 {
		return strings.Contains(foldedText, wanted)
	}
	_, size := utf8.DecodeRuneInString(wanted)
	for from := 0; ; {
		index := strings.Index(foldedText[from:], wanted)
		if index < 0 {
			return false
		}
		start := from + index
		if !wordRuneBefore(foldedText, start) && !wordRuneAfter(foldedText, start+len(wanted)) {
			return true
		}
		from = start + size
	}
}

func ForbiddenTermsIn(text string, terms []string) []string {
	folded := FoldTerm(text)
	found := []string{}
	for _, term := range terms {
		if containsFoldedTerm(folded, term) {
			found = append(found, term)
		}
	}
	return found
}

// Stands for the look-around Go lacks: a refused match is searched again from the next character.
// The pattern must hold no anchor and no word boundary.
func findAccepted(pattern *regexp.Regexp, text string, accept func(groups []int) bool) [][]int {
	found := [][]int{}
	for from := 0; from <= len(text); {
		groups := pattern.FindStringSubmatchIndex(text[from:])
		if groups == nil {
			break
		}
		for i := range groups {
			if groups[i] >= 0 {
				groups[i] += from
			}
		}
		if accept(groups) && groups[1] > groups[0] {
			found = append(found, groups)
			from = groups[1]
			continue
		}
		_, size := utf8.DecodeRuneInString(text[groups[0]:])
		if size == 0 {
			break
		}
		from = groups[0] + size
	}
	return found
}
