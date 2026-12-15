// Pure unit tests of dictated names (ported from tests/test_noms.py and the homonym cases of
// tests/test_identites.py): normalization, slugs, phonetic proximity, homonyms, the
// resolution decision and the flat preview.
package core

import "testing"

func TestNormalizeNameStripsAccentsAndPunctuation(t *testing.T) {
	cases := map[string]string{
		"  Mathieu  VALMONT-Müller ": "mathieu valmont muller",
		"Camille René":               "camille rene",
		"Ferébre":                    "ferebre",
		"":                           "",
		"   ":                        "",
		"naïve façade":               "naive facade",
		"O'Neil":                     "o neil",
	}
	for input, want := range cases {
		if got := NormalizeName(input); got != want {
			t.Errorf("NormalizeName(%q) = %q, want %q", input, got, want)
		}
	}
	// a combining accent folds the same way as the precomposed letter
	if got := NormalizeName("René"); got != "rene" {
		t.Errorf("combining accent: got %q", got)
	}
}

func TestSlugName(t *testing.T) {
	if got := SlugName("Victor Chevalier"); got != "victor-chevalier" {
		t.Fatalf("got %q", got)
	}
	if got := SlugName("Camille René"); got != "camille-rene" {
		t.Fatalf("got %q", got)
	}
	if got := SlugName(""); got != "" {
		t.Fatalf("an empty name slugs empty, got %q", got)
	}
}

func TestNameWordsDropsParticles(t *testing.T) {
	got := NameWords("Gaspard de La Vallée")
	want := []string{"gaspard", "vallee"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestPhoneticKeyFoldsSounds(t *testing.T) {
	// the dictated spellings of one name share a key
	if PhoneticKey("René") != PhoneticKey("Rene") {
		t.Fatalf("rene keys differ: %q vs %q", PhoneticKey("René"), PhoneticKey("Rene"))
	}
	if k := PhoneticKey("phone"); k != PhoneticKey("fone") {
		t.Fatalf("ph folds to f: %q vs %q", k, PhoneticKey("fone"))
	}
	if PhoneticKey("") != "" {
		t.Fatal("an empty word has an empty key")
	}
}

func TestNameProximityDictatedForms(t *testing.T) {
	if got := NameProximity("Ferébre", "Hugo Ferrère"); got < 0.7 {
		t.Errorf("a dictated surname finds the full name: %.3f", got)
	}
	if got := NameProximity("Quillon", "Gaspard Quillon"); got < 0.9 {
		t.Errorf("the surname alone scores high: %.3f", got)
	}
	if got := NameProximity("Mathieu Valmon", "Mathieu Valmont"); got < 0.8 {
		t.Errorf("a dropped letter stays close: %.3f", got)
	}
}

func TestNameProximityDistinctAndEmpty(t *testing.T) {
	if got := NameProximity("Baudin", "Rochefort"); got >= 0.4 {
		t.Errorf("distinct names stay apart: %.3f", got)
	}
	if got := NameProximity("", "x"); got != 0 {
		t.Errorf("an empty query scores 0: %.3f", got)
	}
	if got := NameProximity("lea onur", "Lea Onur"); got != 1 {
		t.Errorf("identical after normalization scores 1: %.3f", got)
	}
}

func TestHomonymIDs(t *testing.T) {
	carriers := []PersonNameRef{
		{ID: 1, Name: "Anne Orsel"}, {ID: 2, Name: "anne ORSEL"},
		{ID: 3, Name: "Paul Example"}, {ID: 4, Name: "王"},
	}
	got := HomonymIDs("Anne Orsel", carriers, 1)
	if len(got) != 1 || got[0] != 2 {
		t.Fatalf("got %v", got)
	}
	if got := HomonymIDs("Paul Example", carriers, 3); len(got) != 0 {
		t.Fatalf("a holder is no homonym of itself: %v", got)
	}
	if got := HomonymIDs("王", carriers, 0); len(got) != 0 {
		t.Fatalf("a name that normalizes empty has no homonym: %v", got)
	}
}

func TestDecideResolution(t *testing.T) {
	if verdict, ids := DecideResolution(nil, 0.8); verdict != ResolutionNone || len(ids) != 0 {
		t.Fatalf("no candidate: %s %v", verdict, ids)
	}
	if verdict, ids := DecideResolution([]ScoredEntity{{ID: 5, Score: 0.9}, {ID: 2, Score: 0.5}}, 0.8); verdict != ResolutionUnique || len(ids) != 1 || ids[0] != 5 {
		t.Fatalf("one candidate: %s %v", verdict, ids)
	}
	verdict, ids := DecideResolution([]ScoredEntity{{ID: 9, Score: 0.9}, {ID: 3, Score: 0.95}, {ID: 7, Score: 0.9}}, 0.8)
	if verdict != ResolutionAmbiguous || len(ids) != 3 || ids[0] != 3 || ids[1] != 7 || ids[2] != 9 {
		t.Fatalf("several, best first then id: %s %v", verdict, ids)
	}
	// the threshold itself counts
	if verdict, _ := DecideResolution([]ScoredEntity{{ID: 1, Score: 0.8}}, 0.8); verdict != ResolutionUnique {
		t.Fatalf("at the threshold: %s", verdict)
	}
}

func TestPreviewTextFlattensAndCuts(t *testing.T) {
	if got := PreviewText("line one\n  line\ttwo", 300); got != "line one line two" {
		t.Fatalf("got %q", got)
	}
	long := PreviewText("word word word word", 10)
	if long != "word word…" {
		t.Fatalf("cut at the limit with an ellipsis: %q", long)
	}
	if got := PreviewText("short", 300); got != "short" {
		t.Fatalf("got %q", got)
	}
}
