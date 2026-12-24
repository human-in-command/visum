// Folds text as the Python migration did (str.strip, str.lower, regles.normaliser). Go's standard library has no
// Unicode normalisation: the fold comes from a table generated from unicodedata (term_fold_table.go).

package store

import (
	"sort"
	"strings"
	"unicode"
)

// pythonSpace reports whether Python's str.isspace holds for r: Go's unicode.IsSpace, plus the information separators
// U+001C to U+001F, which Python strips and Go does not.
func pythonSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

// pythonStripLower is Python's `text.strip().lower()`. Python lowers U+0130 to two characters; the final sigma rule
// of Greek is not applied (an address the migration compares never holds one).
func pythonStripLower(text string) string {
	text = strings.TrimFunc(text, pythonSpace)
	var b strings.Builder
	for _, r := range text {
		if r == 0x130 {
			b.WriteString("i̇")
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// foldForTermMatch is regles.normaliser(text) as far as finding the ASCII terms of a change pattern goes: every
// character that folds to nothing or to one of the letters of those terms is folded as Python folds it, ASCII is
// lowered, and every other character is kept, which breaks a term exactly where its Python fold would.
func foldForTermMatch(text string) string {
	var b strings.Builder
	for _, r := range text {
		if r < 0x80 {
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			b.WriteRune(r)
			continue
		}
		i := sort.Search(len(termFolds), func(i int) bool { return termFolds[i].hi >= r })
		if i < len(termFolds) && termFolds[i].lo <= r {
			b.WriteString(termFolds[i].out)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
