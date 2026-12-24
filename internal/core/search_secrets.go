// Masks secrets in the excerpts shown: false positives are preferred to leaks.
// It protects excerpts only, never the reading at the source; masking is idempotent.

package core

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const SecretMask = "••••"

// Go's \s matches ASCII spaces only: the Unicode spaces are spelled out below,
// so no secret slips past a non-ASCII space.
const (
	secretSpaceClass    = "[ \t\n\v\f\r\u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]"
	secretNonSpaceClass = "[^ \t\n\v\f\r\u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]"
	secretUserClass     = "[^ \t\n\v\f\r\u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000:/@]"
	secretPassClass     = "[^ \t\n\v\f\r\u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000@/]"
	secretTokenWord     = "[^ \t\n\v\f\r\u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000,;/|]"
)

var (
	secretQualifierPattern = `(?:temporaire|provisoire|initial|actuel|nouveau|temporary|temp|new|current|wifi|wi-fi)`                                                                                                                                          //nolint:misspell // label words, shared with Python
	secretLabelPattern     = `(?:mot` + secretSpaceClass + `+de` + secretSpaceClass + `+passe|password|passwd|pwd|mdp|pass|token|secret|api[` + " \t\n\v\f\r_-" + `]?key|apikey|cl[ée]` + secretSpaceClass + `+api|cl[ée]` + secretSpaceClass + `+secr[èe]te)` //nolint:misspell // label words, shared with Python
	secretLabelRe          = regexp.MustCompile(`(?i)(` + secretLabelPattern + `(?:` + secretSpaceClass + `+` + secretQualifierPattern + `)?[*_"'\x60]*)((?:` + secretSpaceClass + `*[:=]` + secretSpaceClass + `*)|(?:` + secretSpaceClass + `+(?:est|is)` + secretSpaceClass + `*[:=]?` + secretSpaceClass + `*)|(?:` + secretSpaceClass + `+))(` + secretNonSpaceClass + `+)`)
	secretBearerRe         = regexp.MustCompile(`(?i)(\bbearer)(` + secretSpaceClass + `+)([A-Za-z0-9._~+/=-]{8,})`)
	secretConnectionRe     = regexp.MustCompile(`(\b[A-Za-z][A-Za-z0-9+.-]*://` + secretUserClass + `+:)(` + secretPassClass + `+)(@)`)
	secretTokenRe          = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]{4,}(?:\.[A-Za-z0-9_-]*)?|\b(?:sk|pk|rk)-[A-Za-z0-9_-]{16,}|\b(?:ghp|gho|ghs|ghu|ghr)_[A-Za-z0-9]{20,}|\bgithub_pat_[A-Za-z0-9_]{20,}|\b(?:AKIA|ASIA)[0-9A-Z]{16}\b|\bxox[bapors]-[A-Za-z0-9-]{10,}`)
	secretIdentifierRe     = regexp.MustCompile(`(?i)(\b(?:identifiant|login|username|user|utilisateur|id)` + secretSpaceClass + `*[:=]` + secretSpaceClass + `*` + secretTokenWord + `+)(` + secretSpaceClass + `*(?:[/|;,]|\bet\b|\band\b)` + secretSpaceClass + `*)(` + secretTokenWord + `{6,})`) //nolint:misspell // identifier labels, shared with Python
	secretLongRe           = regexp.MustCompile(`[A-Za-z0-9+/_=-]{32,}`)
	secretHexRe            = regexp.MustCompile(`^[0-9a-fA-F]{32,}$`)
	secretValueSplitRe     = regexp.MustCompile(`(?s)^(["'\x60(<(\[*_]*)(.*?)(["'\x60>)\]*_.,;:]*)$`)
	secretSepSignalRe      = regexp.MustCompile(`(?i)[:=]|\b(?:est|is)\b`)
	secretSepWholeEstRe    = regexp.MustCompile(`(?i)^` + secretSpaceClass + `+(?:est|is)` + secretSpaceClass + `*$`)
)

var secretStopAfterLabelText = "de du des d le la les l un une pour que qui quoi à a au aux et ou ne n pas sur dans par avec sans en ce cette ces of the to for and or in on your my our ton ta tes votre vos son sa ses mon ma mes notre nos leur est is was sont nécessaire necessaire requis oublié oublie perdu changé change expiré expire reçu recu envoyé envoye bien déjà deja aussi car mais" //nolint:misspell // ordinary words after a label, shared with Python

var secretStopAfterLabel = func() map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(secretStopAfterLabelText) {
		set[word] = true
	}
	return set
}()

func splitSecretValue(value string) (string, string, string) {
	parts := secretValueSplitRe.FindStringSubmatch(value)
	if parts == nil {
		return "", value, ""
	}
	return parts[1], parts[2], parts[3]
}

func allSecretMask(core string) bool {
	for _, r := range core {
		if r != '•' {
			return false
		}
	}
	return len(core) > 0
}

func replaceSecretMatches(text string, re *regexp.Regexp, replace func(groups []string) string) string {
	indexes := re.FindAllStringSubmatchIndex(text, -1)
	if len(indexes) == 0 {
		return text
	}
	var out strings.Builder
	last := 0
	for _, match := range indexes {
		groups := make([]string, len(match)/2)
		for i := range groups {
			if match[2*i] >= 0 {
				groups[i] = text[match[2*i]:match[2*i+1]]
			}
		}
		out.WriteString(text[last:match[0]])
		out.WriteString(replace(groups))
		last = match[1]
	}
	out.WriteString(text[last:])
	return out.String()
}

func labeledSecretValue(label, separator, value, full string) string {
	opening, core, closing := splitSecretValue(value)
	if core == "" || allSecretMask(core) {
		return full
	}
	if !secretSepSignalRe.MatchString(separator) &&
		secretStopAfterLabel[strings.ToLower(strings.TrimRight(core, "'’"))] {
		return full
	}
	if secretSepWholeEstRe.MatchString(separator) {
		switch strings.ToLower(core) {
		case "le", "la", "l", "un", "une", "the", "a":
			return full
		}
	}
	return label + separator + opening + SecretMask + closing
}

func maskLongRun(run string) string {
	if secretHexRe.MatchString(run) {
		return SecretMask
	}
	hasUpper, hasLower, hasDigit := false, false, false
	separators := 0
	for _, r := range run {
		switch {
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsLower(r):
			hasLower = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
		if r == '-' || r == '_' {
			separators++
		}
	}
	if separators >= 3 && (!hasUpper || !hasLower || !hasDigit) {
		return run
	}
	if hasUpper && hasLower && hasDigit {
		return SecretMask
	}
	return run
}

func secretWordBeforeLabel(text string, start int) bool {
	if start == 0 {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(text[:start])
	return r == '@' || r == '.' || r == '-' || isSearchWordChar(r)
}

func maskLongRunsInWords(text string) string {
	var out strings.Builder
	wordStart := -1
	flush := func(end int) {
		if wordStart < 0 {
			return
		}
		word := text[wordStart:end]
		out.WriteString(maskLongRunsInWord(word))
		wordStart = -1
	}
	for index, r := range text {
		if searchSpace(r) {
			flush(index)
			out.WriteRune(r)
			continue
		}
		if wordStart < 0 {
			wordStart = index
		}
	}
	flush(len(text))
	return out.String()
}

func maskLongRunsInWord(word string) string {
	if strings.Contains(word, "://") || strings.HasPrefix(word, "/") ||
		strings.HasPrefix(word, "~") || strings.HasPrefix(word, "www.") ||
		strings.Contains(word, "\\") {
		return word
	}
	indexes := secretLongRe.FindAllStringIndex(word, -1)
	if len(indexes) == 0 {
		return word
	}
	var out strings.Builder
	last := 0
	for _, match := range indexes {
		out.WriteString(word[last:match[0]])
		run := word[match[0]:match[1]]
		if match[0] > 0 && strings.ContainsRune("./~", rune(word[match[0]-1])) {
			out.WriteString(run)
		} else {
			out.WriteString(maskLongRun(run))
		}
		last = match[1]
	}
	out.WriteString(word[last:])
	return out.String()
}

func MaskSecrets(text string) string {
	if text == "" {
		return text
	}
	t := secretConnectionRe.ReplaceAllString(text, "${1}"+SecretMask+"${3}")
	t = secretTokenRe.ReplaceAllString(t, SecretMask)
	t = replaceSecretMatches(t, secretBearerRe, func(groups []string) string {
		return groups[1] + groups[2] + SecretMask
	})
	t = maskLabelledSecrets(t)
	t = replaceSecretMatches(t, secretIdentifierRe, func(groups []string) string {
		return labeledIdentifierValue(groups[1], groups[2], groups[3], groups[0])
	})
	return maskLongRunsInWords(t)
}

func maskLabelledSecrets(text string) string {
	indexes := secretLabelRe.FindAllStringSubmatchIndex(text, -1)
	if len(indexes) == 0 {
		return text
	}
	var out strings.Builder
	last := 0
	for _, match := range indexes {
		out.WriteString(text[last:match[0]])
		if secretWordBeforeLabel(text, match[0]) {
			out.WriteString(text[match[0]:match[1]])
		} else {
			out.WriteString(labeledSecretValue(
				text[match[2]:match[3]], text[match[4]:match[5]], text[match[6]:match[7]],
				text[match[0]:match[1]]))
		}
		last = match[1]
	}
	out.WriteString(text[last:])
	return out.String()
}

func labeledIdentifierValue(identifier, separator, value, full string) string {
	opening, core, closing := splitSecretValue(value)
	hasDigit, hasOther, hasUpper, hasLower := false, false, false, false
	for _, r := range core {
		switch {
		case unicode.IsDigit(r):
			hasDigit = true
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsLower(r):
			hasLower = true
		}
		if !isSearchWordChar(r) && r != '.' && r != '-' && r != '@' {
			hasOther = true
		}
	}
	if core == "" || allSecretMask(core) || (!hasDigit && !hasOther && (!hasUpper || !hasLower)) {
		return full
	}
	return identifier + separator + opening + SecretMask + closing
}
