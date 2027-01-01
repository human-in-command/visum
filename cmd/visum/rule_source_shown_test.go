package main

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

var statedAndInferred = []store.BriefRuleLine{
	{ID: 1, Text: "Warn before any figure", Source: core.RuleSourceOwnerStated},
	{ID: 2, Text: "Answer directly", Source: core.RuleSourceInferred},
}

func TestBriefRulesTellStatedFromInferred(t *testing.T) {
	tr := mustCmdTranslator(t, core.LangFrench)
	raw, err := core.Translate(briefRulesValue(statedAndInferred), tr).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"id":1,"text":"Warn before any figure","source":"stated_by_owner"},` +
		`{"id":2,"text":"Answer directly","source":"inferred"}]`
	if string(raw) != want {
		t.Errorf("got %s\nwant %s", raw, want)
	}
	for lang, words := range map[string][2]string{
		core.LangEnglish: {"(stated_by_owner)", "(inferred)"},
		core.LangFrench:  {"(" + core.RuleSourceOwnerStated + ")", "(" + core.RuleSourceInferred + ")"},
	} {
		lines := briefRulesLines(statedAndInferred, mustCmdTranslator(t, lang))
		for i, word := range words {
			if !strings.HasSuffix(lines[i], word) {
				t.Errorf("%s: %q does not end with %q", lang, lines[i], word)
			}
		}
	}
}

func TestSearchItemNamesTheSourceAndTheNoteAuthor(t *testing.T) {
	tr := mustCmdTranslator(t, core.LangEnglish)
	source, assistant, sender := core.RuleSourceInferred, "assistant", "Daniel"
	for _, c := range []struct {
		item store.SearchResultItem
		want string
	}{
		{store.SearchResultItem{Type: "rule", Source: &source}, `"source":"inferred"`},
		{store.SearchResultItem{Type: "note", Author: &sender, NoteAuthor: &assistant}, `"author":"Daniel","note_author":"assistant"`},
	} {
		raw, err := core.Translate(searchItemValue(c.item, nil), tr).MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), c.want) {
			t.Errorf("got %s, want %s in it", raw, c.want)
		}
	}
}
