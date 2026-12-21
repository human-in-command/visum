// Unit tests of the question words (ported from the word cases of tests/test_passages.py): useful words,
// the FTS5 query text, rare-word weights, word shares, composite names, and the accentless fold.

package core

import (
	"strings"
	"testing"
)

func equalWords(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestUsefulWords(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"Venir à Québec faire des ateliers", []string{"venir", "quebec", "atelier"}},                   //nolint:misspell // case shared with Python
		{"un RFI pour le CE, en 24 ou 2026, de ma tante", []string{"rfi", "ce", "24", "2026", "tante"}}, //nolint:misspell // case shared with Python
		{"le un de", []string{}}, //nolint:misspell // case shared with Python
	}
	for _, c := range cases {
		if got := UsefulWords(c.text); !equalWords(got, c.want) {
			t.Errorf("words of %q: got %q want %q", c.text, got, c.want)
		}
	}
	if got := LexicalQuery([]string{"quebec", "ce"}); got != `"quebec"* OR "ce"` {
		t.Errorf("lexical query: got %q", got)
	}
}

func TestWeightedWordsPart(t *testing.T) {
	weights := WordWeights(map[string]int64{"atelier": 400, "quebec": 3, "venir": 900}, 7000)
	words := NewWeightedWords(weights, false)
	rare := words.Part("the Quebec office")
	common := words.Part("je vais venir aux ateliers")
	if !(rare > common) {
		t.Errorf("rare word does not weigh more: rare %v common %v", rare, common)
	}
	if got := words.Part("nothing here"); got != 0 {
		t.Errorf("no word: got %v", got)
	}
	if got := words.Part("venir à Québec, des ateliers"); got < 0.999 { //nolint:misspell // case shared with Python
		t.Errorf("all words: got %v", got)
	}
	if got := NewWeightedWords(map[string]float64{}, false).Part("anything"); got != 0 {
		t.Errorf("empty weights: got %v", got)
	}
	var nilWords *WeightedWords
	if got := nilWords.Part("anything"); got != 0 {
		t.Errorf("nil weights: got %v", got)
	}
}

func TestWeightedWordsDeterministicOrder(t *testing.T) {
	weights := map[string]float64{"big": 1.0, "tiny1": 1e-16, "tiny2": 1e-16}
	orderedBigFirst := NewWeightedWordsOrdered([]string{"big", "tiny1", "missing", "tiny1", "tiny2"}, weights, false)
	orderedTinyFirst := NewWeightedWordsOrdered([]string{"tiny1", "tiny2", "big"}, weights, false)

	gotBigFirst := make([]string, len(orderedBigFirst.entries))
	for i, e := range orderedBigFirst.entries {
		gotBigFirst[i] = e.word
	}
	if !equalWords(gotBigFirst, []string{"big", "tiny1", "tiny2"}) {
		t.Fatalf("ordered entries (big first): got %v", gotBigFirst)
	}
	gotTinyFirst := make([]string, len(orderedTinyFirst.entries))
	for i, e := range orderedTinyFirst.entries {
		gotTinyFirst[i] = e.word
	}
	if !equalWords(gotTinyFirst, []string{"tiny1", "tiny2", "big"}) {
		t.Fatalf("ordered entries (tiny first): got %v", gotTinyFirst)
	}
	if !(orderedTinyFirst.total > orderedBigFirst.total) {
		t.Fatalf("expected non-associative float sum to follow order: tinyFirst=%v bigFirst=%v",
			orderedTinyFirst.total, orderedBigFirst.total)
	}
	if orderedBigFirst.Part("big") != 1.0 || !(orderedTinyFirst.Part("big") < 1.0) {
		t.Fatalf("unexpected Part shares: bigFirst=%v tinyFirst=%v",
			orderedBigFirst.Part("big"), orderedTinyFirst.Part("big"))
	}

	first := NewWeightedWords(weights, false)
	wantSorted := []string{"big", "tiny1", "tiny2"}
	for run := 0; run < 50; run++ {
		got := NewWeightedWords(weights, false)
		names := make([]string, len(got.entries))
		for i, e := range got.entries {
			names[i] = e.word
		}
		if !equalWords(names, wantSorted) {
			t.Fatalf("run %d sorted entries: got %v want %v", run, names, wantSorted)
		}
		if got.total != first.total || got.Part("big") != first.Part("big") {
			t.Fatalf("run %d non-deterministic sum/share: total %v vs %v", run, got.total, first.total)
		}
	}
}

func TestCompositeNamePatterns(t *testing.T) {
	patterns := CompositeNamePatterns("Jean-Luc Picard") //nolint:misspell // case shared with Python
	if len(patterns) != 1 {
		t.Fatalf("patterns: got %d", len(patterns))
	}
	for _, text := range []string{"jean-luc", "jean luc", "jeanluc", "jean-lucs"} {
		if !patterns[0].MatchString(text) {
			t.Errorf("pattern does not read %q", text)
		}
	}
	if patterns[0].MatchString("first second") {
		t.Error("pattern reads another name")
	}
}

func TestWithoutAccent(t *testing.T) {
	cases := map[string]string{
		"Québec":   "quebec", //nolint:misspell // case shared with Python
		"ÀÉÎ":      "aei",    //nolint:misspell // case shared with Python
		"côté":     "cote",   //nolint:misspell // case shared with Python
		"e\u0301":  "e",
		"plain":    "plain",
		"İstanbul": "istanbul",
	}
	for given, want := range cases {
		if got := WithoutAccent(given); got != want {
			t.Errorf("fold %q: got %q want %q", given, got, want)
		}
	}
	if !strings.Contains(WithoutAccent("Événement"), "evenement") { //nolint:misspell // case shared with Python
		t.Error("fold keeps a marked letter")
	}
}
