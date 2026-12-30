package core

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxSearchChars         = 1500
	MinUsefulSearchChars   = 8
	MaxPersonDocumentChars = 2000
)

func countSearchRunes(text string) int { return utf8.RuneCountInString(text) }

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

func searchSpace(r rune) bool {
	if r > ' ' && r < utf8.RuneSelf {
		return false
	}
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

func CleanSearchText(text string) string {
	if !utf8.ValidString(text) {
		text = string([]rune(text))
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

func cleanSearchText(text string) bool {
	space := true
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

func isSearchInvisible(r rune) bool {
	switch r {
	case '\u00ad', '\u034f', '\u061c', '\u115f', '\u1160', '\u17b4', '\u17b5', '\u180e', '\ufeff':
		return true
	}
	return (r >= '\u200b' && r <= '\u200f') || (r >= '\u202a' && r <= '\u202e') ||
		(r >= '\u2060' && r <= '\u2064')
}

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

func truncateCleanText(cleaned string, limit int) string {
	if countSearchRunes(cleaned) <= limit {
		return cleaned
	}
	return strings.TrimRightFunc(searchRunesPrefix(cleaned, limit), unicode.IsSpace)
}

func UsefulSearchChars(text string) int {
	n := 0
	for _, r := range text {
		if isCJKChar(r) {
			n += 2
		} else if unicode.IsLetter(r) || unicode.IsNumber(r) {
			n++
		}
	}
	return n
}

func HashSearchText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func isSearchWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.In(r, unicode.Mn, unicode.Mc)
}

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
		removed := bannerEndAfter(runes, wordStart, at)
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

func bannerEndAfter(runes []rune, wordStart, at int) int {
	endMark := at + len("BannerStart")
	word := string(runes[wordStart:at])
	if len([]rune(word)) < 6 || (endMark < len(runes) && isSearchWordRune(runes[endMark])) {
		return -1
	}
	closeAt := indexRunesFrom(runes, word+"BannerEnd", endMark)
	if closeAt < 0 || (closeAt != endMark && isSearchWordRune(runes[closeAt-1])) {
		return -1
	}
	after := closeAt + len([]rune(word)) + len("BannerEnd")
	if after < len(runes) && isSearchWordRune(runes[after]) {
		return -1
	}
	return after
}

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

func WithoutAccent(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	for _, r := range text {
		if r == '\u0130' {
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
