// The reading of a Unigram vocabulary, the bulk of a `tokenizer.json`: hundreds of thousands of `["piece", score]`
// pairs, read at every search. The usual form is scanned by hand; anything else is left to encoding/json, which
// also words the refusals. Pure.

package core

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// vocabEntry is one piece of a Unigram vocabulary, its id being its rank.
type vocabEntry struct {
	piece string
	score float64
}

// unigramVocab reads the `vocab` of a Unigram model.
func unigramVocab(raw json.RawMessage) ([]vocabEntry, error) {
	if entries, ok := scanUnigramVocab(string(raw)); ok {
		return entries, nil
	}
	return decodeUnigramVocab(raw)
}

func decodeUnigramVocab(raw json.RawMessage) ([]vocabEntry, error) {
	var pairs [][]json.RawMessage
	if err := json.Unmarshal(raw, &pairs); err != nil {
		return nil, fmt.Errorf("%w: unigram vocab: %w", ErrInvalidTokenizer, err)
	}
	entries := make([]vocabEntry, len(pairs))
	for id, pair := range pairs {
		if len(pair) != 2 {
			return nil, fmt.Errorf("%w: malformed vocab entry at %d", ErrInvalidTokenizer, id)
		}
		if err := json.Unmarshal(pair[0], &entries[id].piece); err != nil {
			return nil, fmt.Errorf("%w: vocab piece at %d: %w", ErrInvalidTokenizer, id, err)
		}
		if err := json.Unmarshal(pair[1], &entries[id].score); err != nil {
			return nil, fmt.Errorf("%w: vocab score at %d: %w", ErrInvalidTokenizer, id, err)
		}
	}
	return entries, nil
}

// scanUnigramVocab scans a vocabulary already known to be valid JSON; false for any other shape than an array of
// pairs of a string and a number.
func scanUnigramVocab(s string) ([]vocabEntry, bool) {
	i := 0
	eat := func(want byte) bool {
		for i < len(s) && (s[i] == ' ' || s[i] == '\n' || s[i] == '\r' || s[i] == '\t') {
			i++
		}
		if i < len(s) && s[i] == want {
			i++
			return true
		}
		return false
	}
	if !eat('[') {
		return nil, false
	}
	entries := []vocabEntry{}
	if eat(']') {
		return entries, true
	}
	for {
		if !eat('[') || !eat('"') {
			return nil, false
		}
		piece, end, ok := scanVocabString(s, i)
		if !ok {
			return nil, false
		}
		i = end
		if !eat(',') {
			return nil, false
		}
		n := strings.IndexByte(s[i:], ']')
		if n < 0 {
			return nil, false
		}
		score, err := strconv.ParseFloat(strings.TrimSpace(s[i:i+n]), 64)
		if err != nil {
			return nil, false
		}
		i += n + 1
		entries = append(entries, vocabEntry{piece: piece, score: score})
		if eat(']') {
			return entries, true
		}
		if !eat(',') {
			return nil, false
		}
	}
}

// scanVocabString reads the string starting after its opening quote at i, and where it ends.
func scanVocabString(s string, i int) (string, int, bool) {
	escaped := false
	for j := i; j < len(s); j++ {
		switch s[j] {
		case '\\':
			escaped = true
			j++
		case '"':
			text := s[i:j]
			if !escaped && utf8.ValidString(text) {
				return text, j + 1, true
			}
			var decoded string
			if err := json.Unmarshal([]byte(s[i-1:j+1]), &decoded); err != nil {
				return "", 0, false
			}
			return decoded, j + 1, true
		}
	}
	return "", 0, false
}
