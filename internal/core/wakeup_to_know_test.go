// Pure unit tests of the person card and the cuts of the `to_know` block (`internal/core/wakeup_to_know.go`).

package core

import (
	"slices"
	"strings"
	"testing"
)

func TestToKnowPersonValueLeavesEmptyKeysOut(t *testing.T) {
	bare := ToKnowPersonValue(ToKnowPerson{ID: 3, Name: "Ada"}).Object
	if !slices.Equal(bare.Keys(), []string{"id", "nom"}) {
		t.Fatalf("bare card keys %v", bare.Keys())
	}
	full := ToKnowPersonValue(ToKnowPerson{
		ID: 3, Name: "Ada", Function: "cto", Organization: "acme", Trust: "haute",
		Instructions: []string{"vouvoyer"}, StatedFacts: []string{"a: b"}, Uncertain: []string{"x=y (suppose)"},
		Note: "n", MoreNotes: "more", History: []Field{{Key: "trust", Value: StringValue("a -> b -> c")}},
	}).Object
	want := []string{"id", "nom", "fonction", "organisation", "confiance", "consignes", "faits_dits",
		"faits_non_certains", "note", "autres_notes", "historique"}
	if !slices.Equal(full.Keys(), want) {
		t.Fatalf("full card keys %v, want %v", full.Keys(), want)
	}
}

func TestNoteExcerptCutsWithAMark(t *testing.T) {
	if got := NoteExcerpt("  a\n\n b  "); got != "a b" {
		t.Fatalf("whitespace must collapse: %q", got)
	}
	long := strings.Repeat("é", ToKnowExcerpt+10)
	got := NoteExcerpt(long)
	if !strings.HasSuffix(got, "…") || len([]rune(got)) != ToKnowExcerpt {
		t.Fatalf("a long note is cut to %d characters with a mark: %d", ToKnowExcerpt, len([]rune(got)))
	}
	if exact := strings.Repeat("a", ToKnowExcerpt); NoteExcerpt(exact) != exact {
		t.Fatal("a note of exactly the bound is kept whole")
	}
}

func TestHistoryFieldsOrder(t *testing.T) {
	fields := HistoryFields(map[string]string{"zeta": "z", "organization": "o", "trust": "t", "alpha": "a", "function": "f"})
	keys := make([]string, len(fields))
	for i, f := range fields {
		keys[i] = f.Key
	}
	want := []string{"trust", "function", "organization", "alpha", "zeta"}
	if !slices.Equal(keys, want) {
		t.Fatalf("order %v, want %v", keys, want)
	}
	if len(HistoryFields(nil)) != 0 {
		t.Fatal("no marker, no history")
	}
}

func TestToKnowCutLines(t *testing.T) {
	tr, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	if got := MorePeopleCut(tr, 2); !strings.Contains(got, "2") {
		t.Fatalf("people cut %q", got)
	}
	if got := MoreRulesCut(tr, 4, "message_received"); !strings.Contains(got, "message_received") {
		t.Fatalf("rules cut %q", got)
	}
	if got := UncertainFactLine(tr, "fonction", "cto", "suppose"); !strings.Contains(got, "cto") || !strings.Contains(got, "(") {
		t.Fatalf("uncertain line %q", got)
	}
}
