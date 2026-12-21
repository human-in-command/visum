// The reading of a structured free value of the command line (ported from `convertir_libre` of `assistant/cli.py`):
// the `pairs` form of `--line`, and the target form of a scope `table:id` (`note add <on>`, `note list --on`): its
// English key and value names become the internal ones at the token, and an old internal name that has another
// English name is refused, as the Python parser does.
package main

import (
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// inverseNames is `_inverse`: English name to internal name over the given categories, dashes stripped on both
// sides; an English name two internal names share is left out, so it is never translated.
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

// internalName is `_interne`: the internal name of an English name; an internal name that has another English
// name is refused; anything else (a text, an id) stands as written.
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

// categoryLookupKeys yields the keys to check in category when refusing a legacy internal name:
// options in names.json carry leading `--` whereas pair keys do not.
func categoryLookupKeys(category, token string) []string {
	if category == core.CategoryOptions && !strings.HasPrefix(token, "-") {
		return []string{token, "--" + token}
	}
	return []string{token}
}

// pairKeys builds the English-to-internal key map for `key=value` pairs: unambiguous entries in
// CategoryOptions take precedence over CategoryKeys so an option name like `send` (`--envoi`) is not
// dropped when CategoryKeys maps multiple synonyms (`envoi`, `envoyer`) to `send`.
func pairKeys() map[string]string {
	keys := inverseNames(core.CategoryKeys)
	for english, french := range inverseNames(core.CategoryOptions) {
		keys[english] = french
	}
	return keys
}

// convertScopeToken reads a `table:id` value (`convertir_libre("cible", ...)`): the word before the
// ":" becomes its internal name among the values and keys, and an internal name that has another
// English name is refused, as the Python parser does. A value without a ":" stands as written.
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

// pythonStrip is str.strip(): the Unicode spaces and the information separators Python also strips.
func pythonStrip(text string) string {
	return strings.TrimFunc(text, func(r rune) bool {
		return r == ' ' || (r >= '\t' && r <= '\r') || (r >= 0x1c && r <= 0x1f) || r == 0x85 || r == 0xa0 ||
			r == 0x1680 || (r >= 0x2000 && r <= 0x200a) || r == 0x2028 || r == 0x2029 || r == 0x202f ||
			r == 0x205f || r == 0x3000
	})
}

// convertPairs reads a `key=value;key=value` value (`convertir_libre("paires", ...)`): each key becomes its
// internal name among the options and keys, each value its internal name — consulting the style field's own
// enum table first (`_valeur_de_champ`), then the global values table. A part without `=` stands as written.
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

// pairFieldValue resolves a pair's value (`_valeur_de_champ`): when the field has a closed style
// enum table, its English names win before falling back to the global values inverse map.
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
