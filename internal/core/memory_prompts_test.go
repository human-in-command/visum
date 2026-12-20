// Pure unit tests of memory prompt assembly and line formatting (`internal/core/memory_prompts.go`).

package core

import (
	"slices"
	"strings"
	"testing"
)

func TestAssembleMemoryPromptsOrderAndOmission(t *testing.T) {
	if _, ok := AssembleMemoryPrompts(nil, nil, nil, nil); ok {
		t.Fatal("empty lists must return ok=false")
	}
	block, ok := AssembleMemoryPrompts(
		[]string{"p1"},
		nil,
		[]string{"t1", "t2"},
		[]string{"f1"},
	)
	if !ok {
		t.Fatal("expected ok=true when non-empty")
	}
	wantKeys := []string{"unqualified_people", "unlinked_topic", "dated_follow_up"}
	if !slices.Equal(block.Keys(), wantKeys) {
		t.Fatalf("keys %v, want %v", block.Keys(), wantKeys)
	}
	all, ok := AssembleMemoryPrompts([]string{"a"}, []string{"b"}, []string{"c"}, []string{"d"})
	if !ok || !slices.Equal(all.Keys(), MemoryPromptKeys) {
		t.Fatalf("full keys %v, want %v", all.Keys(), MemoryPromptKeys)
	}
}

func TestMemoryPromptLines(t *testing.T) {
	tr, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	if got := UnqualifiedPersonLine(tr, 4, "Nadia Essai", "nadia-essai"); !strings.Contains(got, "person:4 (Nadia Essai)") || !strings.Contains(got, "nadia-essai") {
		t.Fatalf("UnqualifiedPersonLine: %q", got)
	}
	if got := UnqualifiedRawLine(tr, "raw@example.com"); !strings.Contains(got, "raw@example.com") {
		t.Fatalf("UnqualifiedRawLine: %q", got)
	}
	if got := DurableFactLine(tr, 4, "Nadia Essai", "nadia-essai"); !strings.Contains(got, "person:4 (Nadia Essai)") || !strings.Contains(got, "note add person:4") {
		t.Fatalf("DurableFactLine: %q", got)
	}
	if got := UnlinkedTopicLine(tr, 12, nil); !strings.Contains(got, "message #12") || strings.Contains(got, "already seen") {
		t.Fatalf("UnlinkedTopicLine without known: %q", got)
	}
	if got := UnlinkedTopicLine(tr, 12, []string{"fx-budget", "fx-ops"}); !strings.Contains(got, "fx-budget, fx-ops") {
		t.Fatalf("UnlinkedTopicLine with known: %q", got)
	}
	if got := UnlinkedTopicPreflightLine(tr); !strings.Contains(got, "topic set SLUG") {
		t.Fatalf("UnlinkedTopicPreflightLine: %q", got)
	}
	if got := DatedFollowUpLine(tr, 15, "to_reply"); !strings.Contains(got, "message #15") || !strings.Contains(got, "--status to_reply") {
		t.Fatalf("DatedFollowUpLine: %q", got)
	}
}
