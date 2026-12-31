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
			for _, command := range tr.refusedIn(cited) {
				if !slices.Contains(named, command) {
					named = append(named, command)
					signIn = signIn || command == "connection"
				}
			}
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

func (tr *Translator) Advice(key string, params ...Param) string {
	return tr.AdviseText(tr.M(key, params...))
}

func (tr *Translator) AdviseToKnow(block OrderedObject) OrderedObject {
	if tr == nil || len(tr.keyRefused) == 0 {
		return block
	}
	out := NewOrderedObject()
	for _, field := range block.Fields() {
		value := field.Value
		switch field.Key {
		case "oublis", "a_verifier", "general_rules_applied":
			value = tr.adviseStrings(value)
		case "etat":
			value = adviseField(value, "rendez_vous_a_deux", func(v Value) Value {
				return adviseField(v, "suite", tr.adviseStrings)
			})
		}
		out.Set(field.Key, value)
	}
	return out
}

func (tr *Translator) adviseStrings(v Value) Value {
	switch v.Kind {
	case ValueString:
		v.Text = tr.AdviseText(v.Text)
	case ValueList:
		items := make([]Value, len(v.List))
		for i, item := range v.List {
			items[i] = tr.adviseStrings(item)
		}
		v.List = items
	case ValueNull, ValueBool, ValueInt, ValueFloat, ValueObject:
	}
	return v
}

func adviseField(v Value, key string, advise func(Value) Value) Value {
	if v.Kind != ValueObject {
		return v
	}
	out := NewOrderedObject()
	for _, field := range v.Object.Fields() {
		if field.Key == key {
			field.Value = advise(field.Value)
		}
		out.Set(field.Key, field.Value)
	}
	return ObjectValue(out)
}

func (tr *Translator) AdviseCommands(commands []string) string {
	if len(commands) == 0 {
		return ""
	}
	if sentence := tr.Advise(nil, "`"+strings.Join(commands, "` `")+"`"); sentence != nil {
		return *sentence
	}
	return ""
}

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

func (tr *Translator) refusedIn(cited string) []string {
	if cited[0] != '`' && cited[0] != '(' {
		return nil
	}
	words := strings.Fields(cited[1 : len(cited)-1])
	if len(words) < 2 || (words[0] != "visum" && words[0] != tr.Prog) {
		return nil
	}
	var found []string
	for _, rest := range barForms(words[1:]) {
		longest := ""
		for _, command := range tr.keyRefused {
			if len(command) > len(longest) && strings.HasPrefix(rest, command+" ") {
				longest = command
			}
		}
		if longest != "" {
			found = append(found, longest)
		}
	}
	return found
}

func barForms(words []string) []string {
	for i, word := range words {
		if !strings.Contains(word, "|") {
			continue
		}
		var out []string
		for _, one := range strings.Split(word, "|") {
			form := slices.Clone(words)
			form[i] = one
			out = append(out, strings.Join(form, " ")+" ")
		}
		return out
	}
	return []string{strings.Join(words, " ") + " "}
}
