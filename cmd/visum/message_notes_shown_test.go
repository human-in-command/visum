package main

import (
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestMessageReadsShowTheirNotes(t *testing.T) {
	native := nativeRead{rt: runtimeConfig{tr: mustCmdTranslator(t, core.LangEnglish), loc: time.UTC}}
	approval, more := "declared: phone call", "and 2 more"
	notes := store.MessageNotes{More: &more, Lines: []store.CaseNoteLine{
		{Object: "message", Text: "Called already", Author: core.OwnerNoteAuthor, Approval: &approval},
	}}
	preflight := &preflightOpenRun{
		native:  native,
		channel: &store.PreflightChannelFull{ID: 1, Ref: "c", Title: "Chat", Type: core.ChannelTypeChat1a1},
		action:  core.PreflightActionMessage,
	}
	reads := func(notes store.MessageNotes) map[string]string {
		return map[string]string{
			"message show":    shownIn(t, messageShowValue(store.MessageShowResult{}, notes, nil, native)),
			"context message": shownIn(t, contextMessageValue(store.ContextMessageResult{}, notes, native)),
			"wakeup show":     shownIn(t, wakeupShownMessageValue(store.WakeupShownMessage{Notes: notes}, native)),
			"preflight open": shownIn(t, preflight.buildOutputValue(1, "2026-10-20T10:00:00Z", []string{"Alice"},
				openRenderInput{toKnow: store.ToKnowBlock{Block: core.NewOrderedObject()}, notes: notes},
				core.NullValue(), core.ListValue(nil), core.ListValue(nil))),
		}
	}
	want := `"notes":[{"object_table":"message","text":"Called already","author":"owner","source":null,` +
		`"approval":"declared: phone call","from":null}],"more_notes":"and 2 more"`
	withNotes := reads(notes)
	for read, shown := range withNotes {
		if !strings.Contains(shown, want) {
			t.Errorf("%s: %s is not in %s", read, want, shown)
		}
	}
	if wantOrder := `"to_know":{},` + want + `,"cases":[]`; !strings.Contains(withNotes["preflight open"], wantOrder) {
		t.Errorf("preflight open: %s is not in %s", wantOrder, withNotes["preflight open"])
	}
	withoutNotes := reads(store.MessageNotes{})
	for read, shown := range withoutNotes {
		if strings.Contains(shown, `"notes"`) || strings.Contains(shown, "more_notes") {
			t.Errorf("%s says something without a note: %s", read, shown)
		}
	}
	if wantEmpty := `"to_know":{},"cases":[]`; !strings.Contains(withoutNotes["preflight open"], wantEmpty) {
		t.Errorf("preflight open without note: %s is not in %s", wantEmpty, withoutNotes["preflight open"])
	}
}
