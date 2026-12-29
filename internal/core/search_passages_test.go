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

func TestSplitPassagesCJKSentenceTerminators(t *testing.T) {
	sentence := "这是一段用于测试中文分句功能的完整句子，用来确认标点切分不会切断句子。"
	text := strings.Repeat(sentence, 15)
	passages := SplitPassages(text)
	if len(passages) <= 1 {
		t.Fatalf("long CJK text not split: %d passages", len(passages))
	}
	for _, passage := range passages {
		if !strings.HasSuffix(passage, "。") || countSearchRunes(passage) > PassageMaxChars {
			t.Errorf("CJK passage shape: len=%d text=%q", countSearchRunes(passage), passage)
		}
	}
	parts := splitPassageSentences("第一句。第二句！第三句？第四句；结尾")
	if len(parts) != 5 || parts[0] != "第一句。" || parts[1] != "第二句！" || parts[2] != "第三句？" || parts[3] != "第四句；" || parts[4] != "结尾" {
		t.Errorf("splitPassageSentences CJK: got %q", parts)
	}
}
