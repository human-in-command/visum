package main

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestQuotedCutTextNamesOnlyAKnownSource(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		tr, err := core.NewTranslator(lang)
		if err != nil {
			t.Fatal(err)
		}
		native := nativeRead{rt: runtimeConfig{tr: tr}}
		named := quotedCutText(store.MessageQuoteCut{WordsRemoved: 12, SourceID: 345}, 67, native)
		if !strings.Contains(named, "345") || !strings.Contains(named, "message show 67 --full") {
			t.Errorf("%s: a known source is named: %q", lang, named)
		}
		unnamed := quotedCutText(store.MessageQuoteCut{WordsRemoved: 12}, 67, native)
		if !strings.HasPrefix(unnamed, "12 ") || strings.Contains(unnamed, "message 0") || !strings.Contains(unnamed, "message show 67 --full") {
			t.Errorf("%s: no source is named: %q", lang, unnamed)
		}
	}
}
