package main

// In edits.
const suggestMaxDistance = 2

// Counted in runes.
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

func closestName(token string, candidates []string) (string, bool) {
	best, bestDistance := "", suggestMaxDistance+1
	for _, c := range candidates {
		if d := editDistance(token, c); d < bestDistance {
			best, bestDistance = c, d
		}
	}
	return best, bestDistance <= suggestMaxDistance
}

// "" when no candidate is close.
func didYouMean(token string, candidates []string) string {
	if c, ok := closestName(token, candidates); ok {
		return ", did you mean " + c + "?"
	}
	return ""
}

// "" when no declared flag is close to an unaccepted token.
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

func choiceNames(choices []string) []string {
	names := make([]string, len(choices))
	for i, internal := range choices {
		names[i] = choiceEnglish(internal)
	}
	return names
}
