package main

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestMessageReadsShowTheirNotes(t *testing.T) {
	native := nativeRead{rt: runtimeConfig{tr: mustCmdTranslator(t, core.LangEnglish)}}
	approval, more := "declared: phone call", "and 2 more"
	notes := store.MessageNotes{More: &more, Lines: []store.CaseNoteLine{
		{Object: "message", Text: "Called already", Author: core.OwnerNoteAuthor, Approval: &approval},
	}}
	reads := func(notes store.MessageNotes) map[string]string {
		return map[string]string{
			"message show":    shownIn(t, messageShowValue(store.MessageShowResult{}, notes, nil, native)),
			"context message": shownIn(t, contextMessageValue(store.ContextMessageResult{}, notes, native)),
			"wakeup show":     shownIn(t, wakeupShownMessageValue(store.WakeupShownMessage{Notes: notes}, native)),
		}
	}
	want := `"notes":[{"object_table":"message","text":"Called already","author":"owner","source":null,` +
		`"approval":"declared: phone call","from":null}],"more_notes":"and 2 more"`
	for read, shown := range reads(notes) {
		if !strings.Contains(shown, want) {
			t.Errorf("%s: %s is not in %s", read, want, shown)
		}
	}
	for read, shown := range reads(store.MessageNotes{}) {
		if strings.Contains(shown, `"notes"`) || strings.Contains(shown, "more_notes") {
			t.Errorf("%s says something without a note: %s", read, shown)
		}
	}
}
