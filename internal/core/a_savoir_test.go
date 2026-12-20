// Pure unit tests of the to-know block (ported from the a_savoir cases): part order and omission,
// the brief cuts, the forgotten lines, and the card shown to the owner.
package core

import (
	"strings"
	"testing"
)

func TestAssembleToKnowOrderAndOmission(t *testing.T) {
	block := AssembleToKnow(ToKnowParts{
		Useful: StringValue("the-state-note"),
		People: ListValue(nil),
		State:  StringValue("the-state"),
	}, []string{"", "cut line"})
	keys := block.Keys()
	want := []string{"etat", "utile", "coupes"}
	if len(keys) != len(want) {
		t.Fatalf("keys %v want %v", keys, want)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("keys %v want %v", keys, want)
		}
	}
}

func TestGeneralRulesLineAndBriefPeople(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	line, ok := GeneralRulesLine(tr, []int64{3, 12})
	if !ok || !strings.Contains(line, "#3, #12") {
		t.Fatalf("line: %q ok=%v", line, ok)
	}
	if _, ok := GeneralRulesLine(tr, nil); ok {
		t.Fatal("no rules, no line")
	}
	people := []Value{
		ObjectValue(NewOrderedObject(
			Field{Key: "id", Value: IntValue(1)},
			Field{Key: "nom", Value: StringValue("Nadia Essai")},
			Field{Key: "notes", Value: StringValue("long note")},
		)),
		ObjectValue(NewOrderedObject(
			Field{Key: "id", Value: IntValue(2)},
			Field{Key: "nom", Value: StringValue("Claire Essai")},
			Field{Key: "notes", Value: StringValue("other note")},
			Field{Key: "fonction", Value: StringValue("Engineer")},
		)),
	}
	brief := BriefPeople(people)
	if _, present := brief[0].Object.Get("notes"); !present {
		t.Fatal("the first person keeps everything")
	}
	if _, present := brief[1].Object.Get("notes"); present {
		t.Fatal("later people lose their notes")
	}
	if _, present := brief[1].Object.Get("fonction"); !present {
		t.Fatal("later people keep who they are")
	}
}

func TestStateWithoutRepeatDropsRepeatedExcerpt(t *testing.T) {
	state := NewOrderedObject(
		Field{Key: "dernier", Value: ObjectValue(NewOrderedObject(
			Field{Key: "message_id", Value: IntValue(9)},
			Field{Key: "extrait", Value: StringValue("words shown elsewhere")},
			Field{Key: "auteur", Value: StringValue("Nadia Essai")},
		))},
		Field{Key: "proposition_1", Value: ObjectValue(NewOrderedObject(
			Field{Key: "message_id", Value: IntValue(9)},
			Field{Key: "extrait", Value: StringValue("kept for the proposal")},
		))},
	)
	out := StateWithoutRepeat(state, []int64{9})
	dernier, _ := out.Get("dernier")
	if _, present := dernier.Object.Get("extrait"); present {
		t.Fatal("a repeated message loses its excerpt")
	}
	prop, _ := out.Get("proposition_1")
	if _, present := prop.Object.Get("extrait"); !present {
		t.Fatal("a proposal keeps its excerpt")
	}
}

func TestForgottenNotesLines(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	lines := ForgottenNotes(tr, ForgottenOptions{
		TopicAbsent: true, KnownTopics: []string{"budget", "renewal"},
		MessageID: ptr(int64(7)), Attachments: []int64{3}, TicketAbsent: true,
	})
	if len(lines) != 3 {
		t.Fatalf("three lines expected: %v", lines)
	}
	if !strings.Contains(lines[0], "budget") {
		t.Fatalf("topic line names the known topics: %q", lines[0])
	}
	if !IsTicketAbsent(true, nil) || IsTicketAbsent(true, []string{"fx-1"}) || IsTicketAbsent(false, nil) {
		t.Fatal("ticket absence wrong")
	}
	if got := PersonOrder(ptr(int64(5)), []int64{2, 5, 2}); len(got) != 2 || got[0] != 5 {
		t.Fatalf("author first, each once: %v", got)
	}
}

func TestMessageCardQuotesWordForWord(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	card := MessageCard(tr, []CardMessage{{
		Author: "Nadia Essai", When: "2026-10-20 08:00", Text: "first line\nsecond line",
		Attachments: []string{"scan.pdf"},
	}}, "The drafted reply.")
	if !strings.Contains(card, "> first line") || !strings.Contains(card, "scan.pdf") ||
		!strings.HasSuffix(card, "The drafted reply.") {
		t.Fatalf("card:\n%s", card)
	}
}

func TestMessageCardSplitsLinesAsPythonDoes(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	card := MessageCard(tr, []CardMessage{{Author: "A", When: "w", Text: "one\r\ntwo  \rthree\u2028four\n\n"}}, "r")
	for _, want := range []string{"> one\n> two\n> three\n> four\n>\n"} {
		if !strings.Contains(card, want) {
			t.Fatalf("lines of a received text: want %q in\n%q", want, card)
		}
	}
	if strings.Contains(card, "\r") {
		t.Fatalf("no carriage return stays in the card: %q", card)
	}
	empty := MessageCard(tr, []CardMessage{{Author: "A", When: "w", Text: ""}}, "r")
	if strings.Contains(empty, "> ") || strings.Contains(empty, ">\n") {
		t.Fatalf("a message with no text quotes nothing: %q", empty)
	}
}
