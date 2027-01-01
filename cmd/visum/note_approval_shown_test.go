package main

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func shownIn(t *testing.T, value core.Value) string {
	t.Helper()
	raw, err := core.Translate(value, mustCmdTranslator(t, core.LangEnglish)).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCardsShowWhereANoteComesFrom(t *testing.T) {
	source, approval := "message:42", "declared: phone call"
	const owner = `"author":"owner","source":null,"approval":"declared: phone call","from":null}`
	const agent = `"author":"assistant","source":"message:42","approval":null,"from":null}`
	person := shownIn(t, personProfileValue(store.PersonProfile{Notes: []store.PersonNoteLine{
		{ID: 1, Text: "Short answers", Author: core.OwnerNoteAuthor, Approval: &approval},
		{ID: 2, Text: "Agreed", Author: "assistant", Source: &source},
	}}))
	file := shownIn(t, caseProfileValue(store.CaseProfile{
		Notes: []store.CaseNoteLine{
			{Text: "Short answers", Author: core.OwnerNoteAuthor, Approval: &approval},
			{Text: "Agreed", Author: "assistant", Source: &source},
		},
		States: []store.CaseStateLine{{State: "ouvert", By: "assistant", Approval: &approval}},
	}))
	for card, shown := range map[string]string{"person": person, "case": file} {
		for _, want := range []string{owner, agent} {
			if !strings.Contains(shown, want) {
				t.Errorf("%s: %s is not in %s", card, want, shown)
			}
		}
	}
	if want := `"reason":null,"approval":"declared: phone call"}`; !strings.Contains(file, want) {
		t.Errorf("%s is not in %s", want, file)
	}
}
