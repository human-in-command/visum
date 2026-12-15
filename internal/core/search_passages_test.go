// Unit tests of the passage cut (ported from tests/test_passages.py): paragraphs, lists and sentences,
// nothing lost and nothing too long, and short pieces joining their neighbor.

package core

import (
	"strings"
	"testing"
)

func TestSplitPassagesParagraphsListsAndSentences(t *testing.T) {
	a := "The first paragraph says one thing, at a fair length for a paragraph."
	b := "The second one says another thing, also at a fair length for a paragraph."
	if got := SplitPassages(a + "\n\n" + b); len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("paragraphs: got %q", got)
	}
	wantList := []string{a, "- " + b + " Twice.", "2. " + b}
	if got := SplitPassages(a + "\n- " + b + " Twice.\n2. " + b); len(got) != len(wantList) {
		t.Fatalf("lists: got %q", got)
	} else {
		for i := range wantList {
			if got[i] != wantList[i] {
				t.Errorf("lists[%d]: got %q want %q", i, got[i], wantList[i])
			}
		}
	}
	phrase := "A sentence of some length that goes on and on until its end. "
	passages := SplitPassages(strings.Repeat(phrase, 20))
	if len(passages) <= 2 {
		t.Fatalf("long text: %d passages", len(passages))
	}
	for _, passage := range passages {
		if !strings.HasSuffix(passage, ".") || countSearchRunes(passage) > PassageMaxChars {
			t.Errorf("passage shape: %q", passage)
		}
	}
}

func TestSplitPassagesNothingLostNothingTooLong(t *testing.T) {
	for _, text := range []string{
		strings.Repeat("word ", 5000),
		strings.Repeat("x", 2000),
		"One.\n\nTwo.\n\nThree.",
		"Salut,\n\n" + strings.Repeat("y z ", 300),
	} {
		passages := SplitPassages(text)
		joined := strings.Join(passages, "")
		strip := func(s string) string {
			return strings.Map(func(r rune) rune {
				if strings.ContainsRune(" \t\n\r", r) {
					return -1
				}
				return r
			}, s)
		}
		if strip(joined) != strip(text) {
			t.Errorf("text lost for %q", text[:20])
		}
		for _, passage := range passages {
			if countSearchRunes(passage) > PassageMaxChars {
				t.Errorf("passage too long: %d runes", countSearchRunes(passage))
			}
		}
	}
}

func TestSplitPassagesShortPiecesJoin(t *testing.T) {
	got := SplitPassages("Salut,\n\nThanks.\n\nBye")
	if len(got) != 1 || got[0] != "Salut, Thanks. Bye" {
		t.Fatalf("short pieces: got %q", got)
	}
	if got := SplitPassages(""); len(got) != 0 {
		t.Fatalf("empty text: got %q", got)
	}
}
