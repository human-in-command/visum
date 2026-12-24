package main

import (
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// An English name two internal names share is left out, so it is never translated.
func inverseNames(categories ...string) map[string]string {
	inverse := map[string]string{}
	ambiguous := map[string]bool{}
	for _, category := range categories {
		table, _ := englishNames().NameTable(category)
		for french, english := range table {
			english = strings.TrimLeft(english, "-")
			french = strings.TrimLeft(french, "-")
			if known, ok := inverse[english]; ok && known != french {
				ambiguous[english] = true
			}
			inverse[english] = french
		}
	}
	for english := range ambiguous {
		delete(inverse, english)
	}
	return inverse
}

func internalName(token string, inverse map[string]string, categories ...string) (string, error) {
	if internal, ok := inverse[token]; ok {
		return internal, nil
	}
	for _, category := range categories {
		table, _ := englishNames().NameTable(category)
		for _, lookup := range categoryLookupKeys(category, token) {
			if english, ok := table[lookup]; ok && strings.TrimLeft(english, "-") != strings.TrimLeft(token, "-") {
				return "", fmt.Errorf("invalid value '%s' (choose from: %s)", token, strings.TrimLeft(english, "-"))
			}
		}
	}
	return token, nil
}

// Options in names.json carry a leading `--`, pair keys do not.
func categoryLookupKeys(category, token string) []string {
	if category == core.CategoryOptions && !strings.HasPrefix(token, "-") {
		return []string{token, "--" + token}
	}
	return []string{token}
}

// CategoryOptions take precedence over CategoryKeys, where several synonyms (`envoi`, `envoyer`) map to `send`
// and would drop an option name (`--envoi`).
func pairKeys() map[string]string {
	keys := inverseNames(core.CategoryKeys)
	for english, french := range inverseNames(core.CategoryOptions) {
		keys[english] = french
	}
	return keys
}

func convertScopeToken(value string) (string, error) {
	table, rest, hasSep := strings.Cut(value, ":")
	if !hasSep {
		return value, nil
	}
	internal, err := internalName(table, inverseNames(core.CategoryValues, core.CategoryKeys),
		core.CategoryValues, core.CategoryKeys)
	if err != nil {
		return "", err
	}
	return internal + ":" + rest, nil
}

// str.strip() of Python also strips the information separators.
func pythonStrip(text string) string {
	return strings.TrimFunc(text, func(r rune) bool {
		return r == ' ' || (r >= '\t' && r <= '\r') || (r >= 0x1c && r <= 0x1f) || r == 0x85 || r == 0xa0 ||
			r == 0x1680 || (r >= 0x2000 && r <= 0x200a) || r == 0x2028 || r == 0x2029 || r == 0x202f ||
			r == 0x205f || r == 0x3000
	})
}

func convertPairs(value string) (string, error) {
	keys := pairKeys()
	values := inverseNames(core.CategoryValues)
	parts := strings.Split(value, ";")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		key, val, found := strings.Cut(part, "=")
		if !found {
			out = append(out, part)
			continue
		}
		internal, err := internalName(pythonStrip(key), keys, core.CategoryOptions, core.CategoryKeys)
		if err != nil {
			return "", err
		}
		out = append(out, internal+"="+pairFieldValue(internal, pythonStrip(val), values))
	}
	return strings.Join(out, ";"), nil
}

func pairFieldValue(field, val string, values map[string]string) string {
	if enumVals, ok := core.StyleEnumValues[field]; ok {
		for _, internal := range enumVals {
			if choiceEnglish(internal) == val {
				return internal
			}
		}
	}
	if mapped, ok := values[val]; ok {
		return mapped
	}
	return val
}
