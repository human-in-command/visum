// Suggestions for a mistyped option name or choice value: the closest known name within two edits, so that an argument
// error can say "did you mean …?". It exists because a typo was reported as a missing argument or without a remedy.
// Pure: it reads and writes nothing.

package main

// suggestMaxDistance is the furthest edit distance at which a known name is suggested.
const suggestMaxDistance = 2

// editDistance is the Levenshtein distance between two strings, counted in runes.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// closestName is the candidate closest to token when one is within suggestMaxDistance edits; a tie keeps the first.
func closestName(token string, candidates []string) (string, bool) {
	best, bestDistance := "", suggestMaxDistance+1
	for _, c := range candidates {
		if d := editDistance(token, c); d < bestDistance {
			best, bestDistance = c, d
		}
	}
	return best, bestDistance <= suggestMaxDistance
}

// didYouMean is the suffix an error adds for a suggestion of token, "" when no candidate is close.
func didYouMean(token string, candidates []string) string {
	if c, ok := closestName(token, candidates); ok {
		return ", did you mean " + c + "?"
	}
	return ""
}

// unknownFlagHint is the suffix for the option-like tokens a command does not accept when one of its declared flags
// is close to one of them, "" otherwise.
func unknownFlagHint(tokens []string, decl commandDecl) string {
	flags := make([]string, 0, len(decl.options))
	for _, opt := range decl.options {
		flags = append(flags, opt.flag)
	}
	for _, token := range tokens {
		name, _, _ := splitOption(token)
		if c, ok := closestName(name, flags); ok {
			return ", did you mean " + c + "?"
		}
	}
	return ""
}

// choiceNames are the English choices of one option, the names a user types.
func choiceNames(choices []string) []string {
	names := make([]string, len(choices))
	for i, internal := range choices {
		names[i] = choiceEnglish(internal)
	}
	return names
}
