package core

import (
	"regexp"
	"slices"
	"strings"
)

const (
	keyAdviceAsk    = "msg.key_advice.ask"
	keyAdviceSignIn = "msg.key_advice.sign_in"
	keyAdviceSaid   = "msg.key_advice.said"
)

func (tr *Translator) SetKeyRefused(commands []string) { tr.keyRefused = commands }

var citedPattern = regexp.MustCompile("`[^`]*`|\"[^\"]*\"|«[^»]*»|“[^”]*”|\\([^()`\"]*\\)")

func (tr *Translator) Advise(fix *string, texts ...string) *string {
	if tr == nil || len(tr.keyRefused) == 0 {
		return fix
	}
	if fix != nil {
		texts = append(slices.Clone(texts), *fix)
	}
	var named []string
	signIn := false
	for _, text := range texts {
		if tr.saysWhoRuns(text) {
			return fix
		}
		for _, cited := range citedPattern.FindAllString(text, -1) {
			command := tr.refusedIn(cited)
			if command == "" || slices.Contains(named, command) {
				continue
			}
			named = append(named, command)
			signIn = signIn || command == "connection"
		}
	}
	if len(named) == 0 {
		return fix
	}
	for i, command := range named {
		named[i] = "`" + tr.Prog + " " + command + "`"
	}
	key := keyAdviceAsk
	if signIn {
		key = keyAdviceSignIn
	}
	sentence := tr.T(key, StringParam("commands", strings.Join(named, ", ")))
	if fix != nil && *fix != "" {
		sentence = strings.TrimSuffix(*fix, ".") + "; " + sentence
	}
	return &sentence
}

func (tr *Translator) AdviseText(text string) string { return *tr.Advise(&text) }

func (tr *Translator) saysWhoRuns(text string) bool {
	lower := strings.ToLower(text)
	for _, catalogue := range []map[string]string{tr.english, tr.french} {
		for _, phrase := range strings.Split(catalogue[keyAdviceSaid], "|") {
			if phrase != "" && strings.Contains(lower, phrase) {
				return true
			}
		}
	}
	return false
}

func (tr *Translator) refusedIn(cited string) string {
	if cited[0] != '`' && cited[0] != '(' {
		return ""
	}
	words := strings.Fields(cited[1 : len(cited)-1])
	if len(words) < 2 || (words[0] != "visum" && words[0] != tr.Prog) {
		return ""
	}
	rest := strings.Join(words[1:], " ") + " "
	found := ""
	for _, command := range tr.keyRefused {
		if len(command) > len(found) && strings.HasPrefix(rest, command+" ") {
			found = command
		}
	}
	return found
}
