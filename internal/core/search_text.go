// The text rules of the search (ported from the text part of `assistant/noyau/recherche.py`): cleaning,
// truncation, the readable form of a text, the security banner a mail filter adds, the accentless fold used
// by the lexical rules, and the hash of an indexed text. Pure: no database, no file, no clock, no model;
// these helpers decide nothing by themselves.

package core

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The indexed-text size rules of the reference (`MAX_CHARS`, `MIN_UTILE`): a document head is cut here, and
// a text holding fewer useful characters than the minimum earns no index entry at all.
const (
	MaxSearchChars       = 1500
	MinUsefulSearchChars = 8
	// MaxPersonDocumentChars is the head limit of a person document, richer than a message (`MAX_CHARS_PERSONNE`).
	MaxPersonDocumentChars = 2000
)

// countSearchRunes is the length of a text in code points, the way Python counts characters.
func countSearchRunes(text string) int { return utf8.RuneCountInString(text) }

// searchRunesPrefix is the first n code points of a text.
func searchRunesPrefix(text string, n int) string {
	if n <= 0 {
		return ""
	}
	count := 0
	for index := range text {
		if count == n {
			return text[:index]
		}
		count++
	}
	return text
}

// searchSpace reports whether Python's text utilities treat r as whitespace here: the Unicode spaces, plus
// the information separators Python also strips.
func searchSpace(r rune) bool {
	if r > ' ' && r < utf8.RuneSelf {
		return false
	}
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

// CleanSearchText collapses every whitespace run to one space and trims the ends (`nettoyer`). The words are copied
// whole, and a text already clean is returned as it is: every message goes through here at each count of the index.
func CleanSearchText(text string) string {
	if !utf8.ValidString(text) {
		text = string([]rune(text)) // one replacement character per invalid byte
	}
	if cleanSearchText(text) {
		return text
	}
	var out strings.Builder
	out.Grow(len(text))
	word := -1 // where the word being read starts, -1 between two words
	endWord := func(end int) {
		if word < 0 {
			return
		}
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(text[word:end])
		word = -1
	}
	for i, r := range text {
		switch {
		case searchSpace(r):
			endWord(i)
		case word < 0:
			word = i
		}
	}
	endWord(len(text))
	return out.String()
}

// cleanSearchText reports whether a valid text is already clean: no whitespace but one space between two words.
func cleanSearchText(text string) bool {
	space := true // a space here would lead the text or follow another one
	for _, r := range text {
		if !searchSpace(r) {
			space = false
			continue
		}
		if r != ' ' || space {
			return false
		}
		space = true
	}
	return !space || text == ""
}

// isSearchInvisible reports whether r is one of the invisible characters mails are padded with.
func isSearchInvisible(r rune) bool {
	switch r {
	case '\u00ad', '\u034f', '\u061c', '\u115f', '\u1160', '\u17b4', '\u17b5', '\u180e', '\ufeff':
		return true
	}
	return (r >= '\u200b' && r <= '\u200f') || (r >= '\u202a' && r <= '\u202e') ||
		(r >= '\u2060' && r <= '\u2064')
}

// ReadableSearchText is a text to be shown (`lisible`): its HTML entities read when it holds any, and the
// invisible padding characters removed.
func ReadableSearchText(text string) string {
	if text == "" {
		return text
	}
	text = UnescapeHTML(text)
	var out strings.Builder
	out.Grow(len(text))
	for _, r := range text {
		if !isSearchInvisible(r) {
			out.WriteRune(r)
		}
	}
	return out.String()
}

// truncateCleanText cuts an already clean text at limit code points (`tronquer`).
func truncateCleanText(cleaned string, limit int) string {
	if countSearchRunes(cleaned) <= limit {
		return cleaned
	}
	return strings.TrimRightFunc(searchRunesPrefix(cleaned, limit), unicode.IsSpace)
}

// UsefulSearchChars counts the letters and numbers of a text (`caracteres_utiles`).
func UsefulSearchChars(text string) int {
	n := 0
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			n++
		}
	}
	return n
}

// HashSearchText is the SHA-256 hex digest of a text (`hash_texte`): the identity an indexed entry is
// compared against to know whether it changed.
func HashSearchText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// isSearchWordRune reports whether r belongs to a word for the banner rule (letters, digits and marks,
// plus _ itself, as Python's word characters do).
func isSearchWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.In(r, unicode.Mn, unicode.Mc)
}

// StripBanner removes what stands between the two marks of the security banner a mail filter puts in the
// mails from outside (`sans_bandeau`): the word before the opening mark, the same word before the closing
// one, everything in between, and nothing else. A text without the opening mark is returned unchanged.
func StripBanner(text string) string {
	if text == "" || !strings.Contains(text, "BannerStart") {
		return text
	}
	runes := []rune(text)
	var out strings.Builder
	start := 0
	for i := 0; i < len(runes); {
		at := indexRunesFrom(runes, "BannerStart", i)
		if at < 0 {
			break
		}
		wordStart := at
		for wordStart > 0 && isSearchWordRune(runes[wordStart-1]) {
			wordStart--
		}
		endMark := at + len("BannerStart")
		word := string(runes[wordStart:at])
		removed := -1
		if len([]rune(word)) >= 6 && (endMark >= len(runes) || !isSearchWordRune(runes[endMark])) {
			if closeAt := indexRunesFrom(runes, word+"BannerEnd", endMark); closeAt >= 0 {
				after := closeAt + len([]rune(word)) + len("BannerEnd")
				if closeAt == endMark || !isSearchWordRune(runes[closeAt-1]) {
					if after >= len(runes) || !isSearchWordRune(runes[after]) {
						removed = after
					}
				}
			}
		}
		if removed < 0 {
			i = at + len("BannerStart")
			continue
		}
		out.WriteString(string(runes[start:wordStart]))
		start = removed
		i = removed
	}
	out.WriteString(string(runes[start:]))
	return out.String()
}

// indexRunesFrom is the index of needle in runes at or after from, or -1.
func indexRunesFrom(runes []rune, needle string, from int) int {
	needleRunes := []rune(needle)
	if len(needleRunes) == 0 {
		return from
	}
	for i := from; i+len(needleRunes) <= len(runes); i++ {
		match := true
		for j, nr := range needleRunes {
			if runes[i+j] != nr {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// WithoutAccent folds a text to lower case without accents (`sans_accent`): the combining marks of
// U+0300 to U+036F fall, and every letter the generated table holds folds to its base letters. A letter
// outside the table keeps its lower-case form, as the Python decomposition keeps it.
func WithoutAccent(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	for _, r := range text {
		if r == '\u0130' {
			// Python lowers this letter to i plus a combining dot, which the range below then drops.
			out.WriteByte('i')
			continue
		}
		if r >= '\u0300' && r <= '\u036f' {
			continue
		}
		lower := unicode.ToLower(r)
		if folded, ok := searchAccentFold[lower]; ok {
			out.WriteString(folded)
			continue
		}
		out.WriteRune(lower)
	}
	return out.String()
}
