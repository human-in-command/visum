package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

func styleItemStored(raw map[string]any, tr *core.Translator) (map[string]any, []string) {
	var refusals []string
	renamed := func(old, current string) {
		refusals = append(refusals, tr.T("msg.style.renamed",
			core.StringParam("ancien", old), core.StringParam("nouveau", current))) //nolint:misspell // message parameter names
	}
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	item := map[string]any{}
	var former []string
	for _, key := range keys {
		i := slices.IndexFunc(core.StyleProposalFields, func(field string) bool { return core.FieldWord(field) == key })
		switch {
		case i >= 0:
			item[core.StyleProposalFields[i]] = raw[key]
		case slices.Contains(core.StyleProposalFields, key):
			former = append(former, key)
			renamed(key, core.FieldWord(key))
		default:
			item[key] = raw[key]
		}
	}
	for _, field := range core.StyleProposalFields {
		word, isText := item[field].(string)
		allowed := styleAllowedWords(field)
		if !isText || allowed == nil {
			continue
		}
		i := slices.IndexFunc(allowed, func(stored string) bool { return core.StateWord(stored) == word })
		switch {
		case i >= 0:
			item[field] = allowed[i]
		case slices.Contains(allowed, word):
			renamed(word, core.StateWord(word))
		}
	}
	for _, key := range former {
		if _, ok := item[key]; !ok {
			item[key] = raw[key]
		}
	}
	return item, refusals
}

func styleAllowedWords(field string) []string {
	if field == "canal_type" {
		return core.StyleChannelTypes
	}
	return core.StyleEnumValues[field]
}

func correctionKey(value string) (string, error) {
	key, val, found := strings.Cut(value, "=")
	if !found {
		return value, nil
	}
	k := pythonStrip(key)
	for _, field := range core.StyleCorrectableFields {
		if core.FieldWord(field) == k {
			return field + "=" + pythonStrip(val), nil
		}
	}
	if slices.Contains(core.StyleCorrectableFields, k) {
		return "", fmt.Errorf("invalid value '%s' (choose from: %s)", k, core.FieldWord(k))
	}
	return k + "=" + pythonStrip(val), nil
}

func styleCorrectionsStored(items []string, tr *core.Translator) ([]string, []string) {
	var out, refusals []string
	for _, item := range items {
		key, val, found := strings.Cut(item, "=")
		if found && slices.Contains(core.StyleProposalFields, key) {
			stored, refused := styleItemStored(map[string]any{core.FieldWord(key): val}, tr)
			refusals = append(refusals, refused...)
			if word, ok := stored[key].(string); ok {
				item = key + "=" + word
			}
		}
		out = append(out, item)
	}
	return out, refusals
}
