package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestAwaitingScreenShowsThePublicCaseState(t *testing.T) {
	tr, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	native := nativeRead{rt: runtimeConfig{loc: time.UTC, tr: tr}}
	result := store.ToHandleAwaitingResult{
		Cases: []core.WaitingCase{{CaseID: 1, Title: "Quote", CaseState: "attente_tiers"}},
	}
	text := strings.Join(awaitingScreen(result, native), "\n")
	if !strings.Contains(text, "waiting_third_party") || strings.Contains(text, "attente_tiers") {
		t.Errorf("the case state is not the public one:\n%s", text)
	}
}

func TestAnEmptyRefusalInTextModeExitsWithUsage(t *testing.T) {
	tr, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := writeFailure("state", &core.RefusalsError{}, time.Time{}, time.UTC, tr, false, &stdout, &stderr)
	if code != exitUsage {
		t.Errorf("exit code %d, want %d", code, exitUsage)
	}
}
