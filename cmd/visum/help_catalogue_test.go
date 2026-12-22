package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/human-in-command/visum"
)

// TestEveryLeafArgumentHasHelpText walks the help catalogue: every option and positional of every leaf command has a
// help key, and that key exists in both locales. Pure: it reads the embedded catalogues only.
func TestEveryLeafArgumentHasHelpText(t *testing.T) {
	c, err := loadHelpCatalogue()
	if err != nil {
		t.Fatal(err)
	}
	locales := map[string]map[string]string{"en": localeKeys(t, visum.EnJSON), "fr": localeKeys(t, visum.FrJSON)}
	for public, entry := range c.Commands {
		if entry.Kind != "leaf" {
			continue
		}
		for _, opt := range entry.Options {
			requireHelpKey(t, public, strings.Join(opt.Flags, " "), opt.Help, locales)
		}
		for _, pos := range entry.Positionals {
			requireHelpKey(t, public, pos.Name, pos.Help, locales)
		}
	}
}

// TestProposalDecideAnswerHasItsOwnHelp checks that --answer of `proposal decide` lists its four values, and not the
// calendar text it used to share with `agenda reply`.
func TestProposalDecideAnswerHasItsOwnHelp(t *testing.T) {
	en := localeKeys(t, visum.EnJSON)
	c, err := loadHelpCatalogue()
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range c.Commands["proposal decide"].Options {
		if opt.Flags[0] != "--answer" {
			continue
		}
		text := en[opt.Help.Key]
		for _, want := range []string{"validated_as_is", "corrected", "refused", "no_follow_up"} {
			if !strings.Contains(text, want) {
				t.Errorf("--answer help %q does not list %s", text, want)
			}
		}
		if strings.Contains(text, "calendar") {
			t.Errorf("--answer help %q still speaks of the calendar", text)
		}
		return
	}
	t.Fatal("proposal decide has no --answer option")
}

// localeKeys reads the keys of one locale file.
func localeKeys(t *testing.T, data []byte) map[string]string {
	t.Helper()
	keys := map[string]string{}
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	return keys
}

// requireHelpKey checks one argument: a help key, present in every locale.
func requireHelpKey(t *testing.T, public, arg string, text catalogueText, locales map[string]map[string]string) {
	t.Helper()
	if text.Key == "" {
		t.Errorf("%s %s: no help key", public, arg)
		return
	}
	for lang, keys := range locales {
		if _, ok := keys[text.Key]; !ok {
			t.Errorf("%s %s: help key %q missing from locales/%s.json", public, arg, text.Key, lang)
		}
	}
}
