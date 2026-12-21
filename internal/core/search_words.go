// The words of a question (ported from `mots_utiles`, `requete_lexicale`, `Mots` and `noms_composes` of
// `assistant/noyau/recherche.py`): which words count, the FTS5 text built from them, what each word weighs
// by how rare it is, and the share of that weight a text holds. Pure: the counts a word weighs by are
// given as values, the database is the caller's.

package core

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// MaxUsefulWords caps the words of a question that count (`MAX_MOTS`).
const MaxUsefulWords = 24

// searchStopWordsText holds the words that say nothing of what is looked for, accentless, in both
// languages of the reference (`MOTS_VIDES`).
var searchStopWordsText = "avec dans pour dont plus sont cette cela nous vous elle leur mais que qui quoi les des une est pas sur par aux ces ses mes nos son ont ete etait avait avoir etre fait faire moi toi lui eux tout tous toute toutes alors donc ils elles on je tu il le la un de du et ou en au se sa ma ta ne si ce comment quand quel quelle quels quelles the and for that this with from have will your about what when where who which was were are is it of to in on at by an as be do does did has had not" //nolint:misspell // function words in both languages, shared with Python

// searchStopWords is the set of searchStopWordsText.
var searchStopWords = func() map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(searchStopWordsText) {
		set[word] = true
	}
	return set
}()

// isSearchWordChar reports whether r belongs to a word token: letters, digits, marks and _ itself, as
// Python's word characters do.
func isSearchWordChar(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.In(r, unicode.Mn, unicode.Mc)
}

// searchWordTokens is the sequence of word tokens of a text, in order, as written.
func searchWordTokens(text string) []string {
	var tokens []string
	start := -1
	for index, r := range text {
		if isSearchWordChar(r) {
			if start < 0 {
				start = index
			}
			continue
		}
		if start >= 0 {
			tokens = append(tokens, text[start:index])
			start = -1
		}
	}
	if start >= 0 {
		tokens = append(tokens, text[start:])
	}
	return tokens
}

// isAllUpperSearch reports whether a token is an acronym: at least one cased letter and none lower-case
// (Python's str.isupper).
func isAllUpperSearch(token string) bool {
	cased := false
	for _, r := range token {
		if unicode.IsUpper(r) {
			cased = true
		} else if unicode.IsLower(r) {
			return false
		}
	}
	return cased
}

// isAllDigitsSearch reports whether a token is all digits (Python's str.isdigit over its runes here).
func isAllDigitsSearch(token string) bool {
	if token == "" {
		return false
	}
	for _, r := range token {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// usefulWordsWithMax is UsefulWords with an explicit cap.
func usefulWordsWithMax(text string, maximum int) []string {
	if maximum <= 0 {
		return []string{}
	}
	out := []string{}
	wholeUpper := isAllUpperSearch(text)
	for _, token := range searchWordTokens(text) {
		word := WithoutAccent(token)
		// An acronym is kept as written: "IT" is not the English pronoun. A two-letter word counts only as
		// a number or an acronym; a longer empty word never counts.
		acronym := countSearchRunes(token) > 1 && isAllUpperSearch(token) && !wholeUpper
		if countSearchRunes(word) < 2 {
			continue
		}
		if !acronym && (searchStopWords[word] || (countSearchRunes(word) == 2 && !isAllDigitsSearch(token))) {
			continue
		}
		if countSearchRunes(word) > 4 {
			if last := []rune(word)[countSearchRunes(word)-1]; last == 's' || last == 'x' {
				word = string([]rune(word)[:countSearchRunes(word)-1])
			}
		}
		found := false
		for _, seen := range out {
			if seen == word {
				found = true
				break
			}
		}
		if !found {
			out = append(out, word)
		}
		if len(out) >= maximum {
			break
		}
	}
	return out
}

// UsefulWords is the words of a question that count (`mots_utiles`): no accent, no empty word, no plural
// mark, each once, at most MaxUsefulWords of them.
func UsefulWords(text string) []string { return usefulWordsWithMax(text, MaxUsefulWords) }

// wholeWordSearch reports whether a word is looked for as it is (short), not by its beginning.
func wholeWordSearch(word string) bool { return countSearchRunes(word) < 4 }

// LexicalQuery is the FTS5 query of these words, any of them (`requete_lexicale`): each word quoted, the
// longer ones also by their beginning so a plural or a feminine form answers.
func LexicalQuery(words []string) string {
	parts := make([]string, len(words))
	for i, word := range words {
		star := "*"
		if wholeWordSearch(word) {
			star = ""
		}
		parts[i] = "\"" + word + "\"" + star
	}
	return strings.Join(parts, " OR ")
}

// WordWeights is {word: weight} from {word: how many messages hold it} (`poids_des_mots`): a rare word
// counts, an ordinary one hardly does. The total is the number of messages.
func WordWeights(counts map[string]int64, total int64) map[string]float64 {
	out := make(map[string]float64, len(counts))
	for word, n := range counts {
		out[word] = math.Log(1 + float64(total)/float64(1+n))
	}
	return out
}

// weightedWord is one question word, its pattern in accentless text, and its weight.
type weightedWord struct {
	word    string
	pattern *regexp.Regexp
	weight  float64
}

// WeightedWords is the words of a question and what each weighs (`Mots`): Part answers the share of that
// weight a text holds, from 0 to 1.
type WeightedWords struct {
	total   float64
	entries []weightedWord
}

// NewWeightedWords builds the weighted words from {word: weight} in sorted key order so the floating
// sum is deterministic. With wholeWords (the `entiers` flag of the reference) a word matches itself or
// its plural, never a longer word that merely begins like it; without it a short word matches as it
// is and a longer one by its beginning.
func NewWeightedWords(weights map[string]float64, wholeWords bool) *WeightedWords {
	order := make([]string, 0, len(weights))
	for word := range weights {
		order = append(order, word)
	}
	sort.Strings(order)
	return NewWeightedWordsOrdered(order, weights, wholeWords)
}

// NewWeightedWordsOrdered builds the weighted words from {word: weight} in the given order (skipping
// duplicates and missing words) so entries and the floating-point total follow the useful-word order
// of the reference.
func NewWeightedWordsOrdered(order []string, weights map[string]float64, wholeWords bool) *WeightedWords {
	out := &WeightedWords{}
	seen := make(map[string]bool, len(order))
	for _, word := range order {
		if seen[word] {
			continue
		}
		weight, ok := weights[word]
		if !ok {
			continue
		}
		seen[word] = true
		fin := ""
		switch {
		case wholeWords:
			fin = `(?:s|x|es)?\b`
		case wholeWordSearch(word):
			fin = `\b`
		}
		out.entries = append(out.entries, weightedWord{
			word:    word,
			pattern: regexp.MustCompile(`\b` + regexp.QuoteMeta(word) + fin),
			weight:  weight,
		})
		out.total += weight
	}
	return out
}

// Part is the share of the question weight a text holds (`Mots.part`): 0 when no word weighs anything.
func (w *WeightedWords) Part(text string) float64 {
	if w == nil || w.total == 0 {
		return 0
	}
	folded := WithoutAccent(text)
	var sum float64
	for _, entry := range w.entries {
		if strings.Contains(folded, entry.word) && entry.pattern.MatchString(folded) {
			sum += entry.weight
		}
	}
	return sum / w.total
}

// CompositeNamePatterns is one pattern per hyphenated name of a text (`noms_composes`): all its parts, in
// order, joined, hyphenated, spaced or run together, each part optionally pluralised at the end. Patterns
// match accentless lower-case text, as Part does.
func CompositeNamePatterns(text string) []*regexp.Regexp {
	folded := WithoutAccent(text)
	var patterns []*regexp.Regexp
	runes := []rune(folded)
	for i := 0; i < len(runes); {
		if !isSearchWordChar(runes[i]) {
			i++
			continue
		}
		parts := []string{}
		j := i
		for j < len(runes) && isSearchWordChar(runes[j]) {
			j++
		}
		parts = append(parts, string(runes[i:j]))
		k := j
		for k+1 < len(runes) && runes[k] == '-' && isSearchWordChar(runes[k+1]) {
			next := k + 1
			for next < len(runes) && isSearchWordChar(runes[next]) {
				next++
			}
			parts = append(parts, string(runes[k+1:next]))
			k = next
		}
		if len(parts) > 1 {
			quoted := make([]string, len(parts))
			for index, part := range parts {
				quoted[index] = regexp.QuoteMeta(part)
			}
			patterns = append(patterns,
				regexp.MustCompile(`\b`+strings.Join(quoted, `[-\s]?`)+`(?:s|x|es)?\b`))
		}
		i = k
	}
	return patterns
}
