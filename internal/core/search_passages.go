// Passage lengths count code points, as Python counts characters.

package core

import (
	"strings"
	"unicode"
)

// The version rises when the cut changes: passages are then made again.
const (
	PassageVersion    = 1
	PassageMaxChars   = 350
	PassageShortChars = 60
)

func passageRunes(text string) []rune { return []rune(text) }

func passageTrim(text string) string { return strings.TrimFunc(text, unicode.IsSpace) }

func isPassageListBullet(r rune) bool {
	switch r {
	case '-', '–', '•', '*', '·', '‣', '▪', 'o':
		return true
	}
	return false
}

func passageListAt(runes []rune, at int) bool {
	i := at
	for i < len(runes) && (runes[i] == ' ' || runes[i] == '\t') {
		i++
	}
	if i >= len(runes) {
		return false
	}
	if isPassageListBullet(runes[i]) {
		return i+1 < len(runes) && (runes[i+1] == ' ' || runes[i+1] == '\t' || runes[i+1] == '\u00a0')
	}
	digits := 0
	for i < len(runes) && unicode.IsDigit(runes[i]) {
		i++
		digits++
	}
	if digits == 0 || digits > 2 || i >= len(runes) {
		return false
	}
	if runes[i] != '.' && runes[i] != ')' {
		return false
	}
	return i+1 < len(runes) && (runes[i+1] == ' ' || runes[i+1] == '\t' || runes[i+1] == '\u00a0')
}

func blankLineEnd(runes []rune, at int) (int, bool) {
	lastBreak := -1
	j := at
	for j < len(runes) && searchSpace(runes[j]) {
		if runes[j] == '\n' {
			lastBreak = j
		}
		j++
	}
	if lastBreak <= at {
		return 0, false
	}
	return lastBreak + 1, true
}

func splitPassageBlocks(text string) []string {
	runes := passageRunes(text)
	var blocks []string
	start := 0
	for i := 0; i < len(runes); {
		if runes[i] != '\n' {
			i++
			continue
		}
		if end, ok := blankLineEnd(runes, i); ok {
			blocks = append(blocks, string(runes[start:i]))
			start = end
			i = end
			continue
		}
		if passageListAt(runes, i+1) {
			blocks = append(blocks, string(runes[start:i]))
			i++
			start = i
			continue
		}
		i++
	}
	return append(blocks, string(runes[start:]))
}

func isPassageSentenceEnd(r rune) bool {
	switch r {
	case '.', '!', '?', '…', ';':
		return true
	}
	return false
}

func isCJKSentenceEnd(r rune) bool {
	switch r {
	case '。', '！', '？', '；':
		return true
	}
	return false
}

func splitPassageSentences(block string) []string {
	runes := passageRunes(block)
	var parts []string
	start := 0
	for i := 0; i < len(runes); {
		if runes[i] == '\n' {
			parts = append(parts, string(runes[start:i]))
			i++
			start = i
			continue
		}
		if isCJKSentenceEnd(runes[i]) {
			j := i + 1
			for j < len(runes) && searchSpace(runes[j]) {
				j++
			}
			parts = append(parts, string(runes[start:i+1]))
			start = j
			i = j
			continue
		}
		if isPassageSentenceEnd(runes[i]) {
			j := i + 1
			if j < len(runes) && searchSpace(runes[j]) {
				for j < len(runes) && searchSpace(runes[j]) {
					j++
				}
				parts = append(parts, string(runes[start:i+1]))
				start = j
				i = j
				continue
			}
		}
		i++
	}
	return append(parts, string(runes[start:]))
}

func cutLongBlock(block string) []string {
	var out []string
	current := ""
	appendCurrent := func() {
		if current != "" {
			out = append(out, current)
			current = ""
		}
	}
	for _, sentence := range splitPassageSentences(block) {
		phrase := CleanSearchText(sentence)
		phraseRunes := passageRunes(phrase)
		for len(phraseRunes) > PassageMaxChars {
			appendCurrent()
			cut := PassageMaxChars
			for k := PassageMaxChars - 1; k >= PassageMaxChars/2; k-- {
				if phraseRunes[k] == ' ' {
					cut = k
					break
				}
			}
			out = append(out, passageTrim(string(phraseRunes[:cut])))
			phraseRunes = passageRunes(passageTrim(string(phraseRunes[cut:])))
		}
		phrase = string(phraseRunes)
		if current != "" && len(passageRunes(current))+1+len(phraseRunes) > PassageMaxChars {
			appendCurrent()
			current = phrase
		} else {
			current = passageTrim(current + " " + phrase)
		}
	}
	appendCurrent()
	return out
}

func SplitPassages(text string) []string {
	out := []string{}
	for _, block := range splitPassageBlocks(text) {
		block = passageTrim(block)
		if block == "" {
			continue
		}
		var pieces []string
		if len(passageRunes(block)) > PassageMaxChars {
			pieces = cutLongBlock(block)
		} else {
			pieces = []string{CleanSearchText(block)}
		}
		for _, piece := range pieces {
			lastLen := 0
			if len(out) > 0 {
				lastLen = len(passageRunes(out[len(out)-1]))
			}
			if len(out) > 0 && (lastLen < PassageShortChars || len(passageRunes(piece)) < PassageShortChars) &&
				lastLen+1+len(passageRunes(piece)) <= PassageMaxChars {
				out[len(out)-1] += " " + piece
			} else {
				out = append(out, piece)
			}
		}
	}
	return out
}
