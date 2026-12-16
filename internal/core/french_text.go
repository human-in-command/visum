// The French detector (ported from `assistant/francais.py`): why a text reads as French, with or without accents. It
// guards what must be in English (the messages of the program, an export). Pure. What is not prose is left out
// first: names between backquotes, placeholders, option names, addresses, SQL.

package core

import (
	"regexp"
	"sort"
	"strings"
)

// frenchAccents holds the characters that make a text French by themselves.
const frenchAccents = "éèêëàâäîïôöùûüçœÉÈÊËÀÂÄÎÏÔÖÙÛÜÇŒ«»"

// frenchFunctionWords are ambiguous alone: it takes two different ones.
var frenchFunctionWords = wordSet(
	"le la les un une des du au aux ce cet cette ces est sont sans avec pour dans sur pas ne ni ou et que qui quoi", //nolint:misspell // French words to detect
	"dont leur leurs nous vous ils elles deja aucun aucune jamais rien seulement depuis selon",                      //nolint:misspell // French words to detect
	"chaque puis donc mais encore toujours trop tres peut doit faut avoir etre fait faire tous toutes tout toute",   //nolint:misspell // French words to detect
)

// frenchOnlyWords have no common English homograph: one is enough.
var frenchOnlyWords = wordSet(
	"introuvable introuvables attendu attendue attendus illisible illisibles inconnu inconnue inconnus refusee", //nolint:misspell // French words to detect
	"manquant manquante manquants requis requise interdit interdite interdits invalide invalides reessayer",     //nolint:misspell // French words to detect
	"utiliser verifier absente erreur lecture ecriture echec reussi envoye envoyee",                             //nolint:misspell // French words to detect
)

var (
	frenchIgnoredPattern = regexp.MustCompile("`[^`]*`" + `|\{[^}]*\}|%[-#0 +]*\p{Nd}*(?:\.\p{Nd}+)?[sdifr]|--[a-z0-9-]+|https?://` + guardNotSpace + `+`)
	frenchWordPattern    = regexp.MustCompile(`[` + guardWordSet + `]+(?:'[a-zA-Z]+)?`)
	frenchSQLPattern     = regexp.MustCompile(`(?i)^[` + guardSpaceSet + `]*(?:SELECT|INSERT|UPDATE|DELETE|CREATE|WITH|ALTER|DROP|PRAGMA|REPLACE)(?:[^` + guardWordSet + `]|$)`)
	frenchDigitPattern   = regexp.MustCompile(`\p{Nd}`)
	frenchElisionPattern = regexp.MustCompile(`^(?:l|d|n|qu|j|s|c)'[a-z]`)
)

// wordSet is the set of the words of some lines.
func wordSet(lines ...string) map[string]bool {
	words := map[string]bool{}
	for _, line := range lines {
		for _, word := range strings.Fields(line) {
			words[word] = true
		}
	}
	return words
}

// FrenchReasons says what makes a text read as French (`raisons`), an empty list when nothing does.
func FrenchReasons(text string) []string {
	reasons := []string{}
	trimmed := strings.TrimFunc(text, searchSpace)
	if trimmed == "" || frenchSQLPattern.MatchString(text) {
		return reasons
	}
	if strings.IndexFunc(trimmed, searchSpace) < 0 && !strings.ContainsAny(text, frenchAccents) {
		return reasons // one token without an accent is an identifier
	}
	prose := frenchIgnoredPattern.ReplaceAllLiteralString(text, " ")
	if strings.ContainsAny(prose, frenchAccents) {
		reasons = append(reasons, "accent")
	}
	count := 0
	function, only, elisions := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, raw := range frenchWordPattern.FindAllString(prose, -1) {
		if strings.Contains(raw, "_") || frenchDigitPattern.MatchString(raw) {
			continue // a name, not prose
		}
		word := lowerText(raw)
		count++
		if frenchFunctionWords[word] {
			function[word] = true
		}
		if frenchOnlyWords[word] {
			only[word] = true
		}
		if frenchElisionPattern.MatchString(word) {
			elisions[word] = true
		}
	}
	if count < 2 && len(reasons) == 0 {
		return reasons // a word alone is no sentence
	}
	if len(function) >= 2 {
		reasons = append(reasons, "function words: "+joinedWords(function))
	}
	if len(elisions) > 0 {
		reasons = append(reasons, "elision: "+joinedWords(elisions))
	}
	if len(only) > 0 {
		reasons = append(reasons, "words: "+joinedWords(only))
	}
	return reasons
}

// joinedWords lists a set of words, sorted.
func joinedWords(words map[string]bool) string {
	list := []string{}
	for word := range words {
		list = append(list, word)
	}
	sort.Strings(list)
	return strings.Join(list, ", ")
}

// IsFrench reports whether a text reads as French (`est_francais`).
func IsFrench(text string) bool { return len(FrenchReasons(text)) > 0 }
