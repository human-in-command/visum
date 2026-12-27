package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func mustCmdTranslator(t *testing.T, lang string) *core.Translator {
	t.Helper()
	tr, err := core.NewTranslator(lang)
	if err != nil {
		t.Fatalf("NewTranslator(%q): %v", lang, err)
	}
	return tr
}

func TestDemoTryCommandsStartsWithBriefToday(t *testing.T) {
	tries := demoTryCommands("visum", "visum-demo/demo.db", 42, false)
	if len(tries) == 0 || !strings.HasSuffix(tries[0], " brief --today") {
		t.Fatalf("first try command = %v, want brief --today", tries)
	}
	for _, cmd := range tries {
		if strings.HasSuffix(cmd, " to-handle") {
			t.Fatalf("unexpected to-handle in demo tries: %v", tries)
		}
	}
}

func TestSearchSemanticFallbackNotices(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		tr := mustCmdTranslator(t, lang)

		_, warnMissing := searchSemanticFallback(tr, []string{"model.onnx"}, 0, nil, nil, nil)
		if strings.Contains(warnMissing, "unavailable") || strings.Contains(warnMissing, "indisponible") {
			t.Fatalf("%s missing: informational notice expected, got %q", lang, warnMissing)
		}
		if !strings.Contains(warnMissing, "search install") {
			t.Fatalf("%s missing: expected search install hint, got %q", lang, warnMissing)
		}

		_, warnEmpty := searchSemanticFallback(tr, nil, 0, nil, nil, nil)
		if strings.Contains(warnEmpty, "unavailable") || strings.Contains(warnEmpty, "indisponible") {
			t.Fatalf("%s empty index: informational notice expected, got %q", lang, warnEmpty)
		}
		if !strings.Contains(warnEmpty, "search index") {
			t.Fatalf("%s empty index: expected search index hint, got %q", lang, warnEmpty)
		}

		emptyReason := "the search index is empty for this model"
		_, warnEmptyWithReason := searchSemanticFallback(tr, nil, 0, nil, &emptyReason, nil)
		if strings.Contains(warnEmptyWithReason, "unavailable") || strings.Contains(warnEmptyWithReason, "indisponible") {
			t.Fatalf("%s empty index with answerReason: informational notice expected, got %q", lang, warnEmptyWithReason)
		}
		if !strings.Contains(warnEmptyWithReason, "search index") {
			t.Fatalf("%s empty index with answerReason: expected search index hint, got %q", lang, warnEmptyWithReason)
		}

		_, warnInit := searchSemanticFallback(tr, nil, 5, nil, nil, errors.New("onnx init failed"))
		if !strings.Contains(warnInit, "unavailable") && !strings.Contains(warnInit, "indisponible") {
			t.Fatalf("%s initErr: failure notice expected, got %q", lang, warnInit)
		}

		answerReason := "timeout"
		_, warnAnswer := searchSemanticFallback(tr, nil, 5, nil, &answerReason, nil)
		if !strings.Contains(warnAnswer, "unavailable") && !strings.Contains(warnAnswer, "indisponible") {
			t.Fatalf("%s answerReason: failure notice expected, got %q", lang, warnAnswer)
		}
	}
}
