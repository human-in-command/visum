package core

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const (
	MaxUsefulWords  = 24
	searchWordStart = `(?:^|[^\p{L}\p{N}\p{Mn}\p{Mc}_]|[\p{Han}\p{Hiragana}\p{Katakana}\x{30fc}\x{ff70}\x{ff9e}\x{ff9f}])`
	searchWordEnd   = `(?:$|[^\p{L}\p{N}\p{Mn}\p{Mc}_]|[\p{Han}\p{Hiragana}\p{Katakana}\x{30fc}\x{ff70}\x{ff9e}\x{ff9f}])`
)

var searchStopWordsText = "avec dans pour dont plus sont cette cela nous vous elle leur mais que qui quoi les des une est pas sur par aux ces ses mes nos son ont ete etait avait avoir etre fait faire moi toi lui eux tout tous toute toutes alors donc ils elles on je tu il le la un de du et ou en au se sa ma ta ne si ce comment quand quel quelle quels quelles the and for that this with from have will your about what when where who which was were are is it of to in on at by an as be do does did has had not" //nolint:misspell // function words in both languages, shared with Python

var searchStopWords = func() map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(searchStopWordsText) {
		set[word] = true
	}
	return set
}()

func isCJKChar(r rune) bool {
	if r < 0x80 {
		return false
	}
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) ||
		r == '\u30fc' || r == '\uff70' || r == '\uff9e' || r == '\uff9f'
}

func ContainsCJK(text string) bool {
	for _, r := range text {
		if isCJKChar(r) {
			return true
		}
	}
	return false
}

func SegmentCJKForFTS(text string) string {
	if !ContainsCJK(text) {
		return text
	}
	var out strings.Builder
	out.Grow(len(text) + len(text)/2)
	hasOutput := false
	lastWasSpace := false
	prevWasCJK := false
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			out.WriteRune(r)
			hasOutput = true
			lastWasSpace = true
			prevWasCJK = false
		case isCJKChar(r):
			if hasOutput && !lastWasSpace {
				out.WriteByte(' ')
			}
			out.WriteRune(r)
			hasOutput = true
			lastWasSpace = false
			prevWasCJK = true
		default:
			if prevWasCJK {
				out.WriteByte(' ')
			}
			out.WriteRune(r)
			hasOutput = true
			lastWasSpace = false
			prevWasCJK = false
		}
	}
	return out.String()
}

func isSearchWordChar(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.In(r, unicode.Mn, unicode.Mc)
}

func searchWordTokens(text string) []string {
	var tokens []string
	start := -1
	inCJK := false
	for index, r := range text {
		if isSearchWordChar(r) {
			cjk := isCJKChar(r)
			if start < 0 {
				start = index
				inCJK = cjk
			} else if cjk != inCJK {
				tokens = append(tokens, text[start:index])
				start = index
				inCJK = cjk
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

func appendUniqueWord(out []string, word string) []string {
	for _, seen := range out {
		if seen == word {
			return out
		}
	}
	return append(out, word)
}

func cjkUsefulTerms(token string) []string {
	runes := []rune(token)
	if len(runes) <= 2 {
		return []string{token}
	}
	terms := make([]string, 0, len(runes)-1)
	for i := 0; i+1 < len(runes); i++ {
		terms = append(terms, string(runes[i:i+2]))
	}
	return terms
}

func usefulWordsWithMax(text string, maximum int) []string {
	if maximum <= 0 {
		return []string{}
	}
	out := []string{}
	wholeUpper := isAllUpperSearch(text) && !ContainsCJK(text)
	for _, token := range searchWordTokens(text) {
		for _, word := range usefulTermsOf(token, wholeUpper) {
			out = appendUniqueWord(out, word)
			if len(out) >= maximum {
				return out
			}
		}
	}
	return out
}

func usefulTermsOf(token string, wholeUpper bool) []string {
	if ContainsCJK(token) {
		return cjkUsefulTerms(token)
	}
	word := WithoutAccent(token)
	// An acronym is kept as written: "IT" is not the English pronoun.
	acronym := countSearchRunes(token) > 1 && isAllUpperSearch(token) && !wholeUpper
	if countSearchRunes(word) < 2 {
		return nil
	}
	if !acronym && (searchStopWords[word] || (countSearchRunes(word) == 2 && !isAllDigitsSearch(token))) {
		return nil
	}
	if countSearchRunes(word) > 4 {
		if last := []rune(word)[countSearchRunes(word)-1]; last == 's' || last == 'x' {
			word = string([]rune(word)[:countSearchRunes(word)-1])
		}
	}
	return []string{word}
}

func UsefulWords(text string) []string { return usefulWordsWithMax(text, MaxUsefulWords) }

func wholeWordSearch(word string) bool { return countSearchRunes(word) < 4 }

func LexicalQuery(words []string) string {
	parts := make([]string, len(words))
	for i, word := range words {
		if ContainsCJK(word) {
			parts[i] = `"` + SegmentCJKForFTS(word) + `"`
			continue
		}
		star := "*"
		if wholeWordSearch(word) {
			star = ""
		}
		parts[i] = "\"" + word + "\"" + star
	}
	return strings.Join(parts, " OR ")
}

// The total is the number of messages.
func WordWeights(counts map[string]int64, total int64) map[string]float64 {
	out := make(map[string]float64, len(counts))
	for word, n := range counts {
		out[word] = math.Log(1 + float64(total)/float64(1+n))
	}
	return out
}

type weightedWord struct {
	word    string
	pattern *regexp.Regexp
	weight  float64
}

type WeightedWords struct {
	total   float64
	entries []weightedWord
}

func NewWeightedWords(weights map[string]float64, wholeWords bool) *WeightedWords {
	order := make([]string, 0, len(weights))
	for word := range weights {
		order = append(order, word)
	}
	sort.Strings(order)
	return NewWeightedWordsOrdered(order, weights, wholeWords)
}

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
		var pattern *regexp.Regexp
		if !ContainsCJK(word) {
			fin := ""
			switch {
			case wholeWords:
				fin = `(?:s|x|es)?` + searchWordEnd
			case wholeWordSearch(word):
				fin = searchWordEnd
			}
			pattern = regexp.MustCompile(searchWordStart + regexp.QuoteMeta(word) + fin)
		}
		out.entries = append(out.entries, weightedWord{
			word:    word,
			pattern: pattern,
			weight:  weight,
		})
		out.total += weight
	}
	return out
}

// 0 when no word weighs anything.
func (w *WeightedWords) Part(text string) float64 {
	if w == nil || w.total == 0 {
		return 0
	}
	folded := WithoutAccent(text)
	var sum float64
	for _, entry := range w.entries {
		if strings.Contains(folded, entry.word) && (entry.pattern == nil || entry.pattern.MatchString(folded)) {
			sum += entry.weight
		}
	}
	return sum / w.total
}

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
				regexp.MustCompile(searchWordStart+strings.Join(quoted, `[-\s]?`)+`(?:s|x|es)?`+searchWordEnd))
		}
		i = k
	}
	return patterns
}
