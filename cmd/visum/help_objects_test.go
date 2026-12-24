package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestEveryObjectHasASummaryInBothLanguages(t *testing.T) {
	for _, lang := range []string{core.LangEnglish, core.LangFrench} {
		tr, err := core.NewTranslator(lang)
		if err != nil {
			t.Fatal(err)
		}
		for word := range objectEffects() {
			text, ok := objectSummary(word)
			if !ok {
				t.Errorf("object %q has no summary", word)
				continue
			}
			if got := resolveHelpText(tr, text); got == text.Key || got == "" {
				t.Errorf("object %q has no %s text", word, lang)
			}
		}
	}
}

func TestOneSentenceKeepsOneLine(t *testing.T) {
	cases := []struct {
		name, text, want string
		limit            int
	}{
		{"sentence", "send a reply. Then wait.", "send a reply", 40},
		{"fits", "list the topics", "list the topics", 40},
		{"clause", "place a BLOCK in the owner's calendar (tagged subject, no attendees; pre-flight)", "place a BLOCK in the owner's calendar", 50},
		{"comma", "accept, decline, or tentatively respond to an invitation (pre-flight, commits)", "accept, decline, or tentatively respond to an invitation", 60},
		{"word", "one two three four five six seven eight nine ten", "one two three...", 20},
		{"abbreviation", "connect the app (e.g. device code flow) and stop", "connect the app (e.g. device code flow) and stop", 80},
	}
	for _, c := range cases {
		if got := oneSentence(c.text, c.limit); got != c.want {
			t.Errorf("%s: oneSentence = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestEveryObjectIsInExactlyOneGroup(t *testing.T) {
	known := map[string]bool{}
	for _, use := range objectUses {
		known[use.use] = true
	}
	placed := map[string]int{}
	for _, row := range objectOverview {
		if !known[row.use] {
			t.Errorf("object %q is in an unknown group %q", row.word, row.use)
		}
		placed[row.word]++
	}
	for word := range objectEffects() {
		if placed[word] != 1 {
			t.Errorf("object %q is in %d groups, want exactly 1", word, placed[word])
		}
	}
	for word, n := range placed {
		if _, ok := objectEffects()[word]; !ok {
			t.Errorf("overview names %q, which is not an object of the command table (%d rows)", word, n)
		}
	}
}
