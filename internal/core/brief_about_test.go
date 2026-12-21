// Pure tests of the rules of `brief --about`.

package core

import (
	"reflect"
	"testing"
)

func TestAboutSaidNeedsWeightAndCompositeNames(t *testing.T) {
	words := NewWeightedWords(map[string]float64{"jean": 1, "martin": 1}, true)
	said := AboutSaid(words, CompositeNamePatterns("Jean-Martin"))
	if !said("a mail from Jean-Martin about the budget") {
		t.Fatal("a text with every word and the composite name must say it")
	}
	if said("Jean and Martin met") {
		t.Fatal("the hyphenated name is missing: the text must not say it")
	}
	if said("nothing here") {
		t.Fatal("no word held: the text must not say it")
	}
}

func TestAboutPeopleNamed(t *testing.T) {
	people := []AboutPerson{
		{ID: 1, Names: []string{"Camille Dupont", "camille-dupont"}},
		{ID: 2, Names: []string{"Camille Durand", "camille-durand", "Cam"}},
		{ID: 3, Names: []string{"Daniel Okafor", ""}},
	}
	if got := AboutPeopleNamed("camille", people); !reflect.DeepEqual(got, []int64{1, 2}) {
		t.Fatalf("partial match: got %v", got)
	}
	if got := AboutPeopleNamed("Camille Dupont", people); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("exact match wins: got %v", got)
	}
	if got := AboutPeopleNamed("Écrire", people); len(got) != 0 {
		t.Fatalf("no match: got %v", got)
	}
}

func TestAboutSimilarIDsKeepsTheLastAppearanceOrder(t *testing.T) {
	got := AboutSimilarIDs([]int64{5, 7, 5, 9, 11})
	if !reflect.DeepEqual(got, []int64{7, 5, 9}) {
		t.Fatalf("got %v", got)
	}
}
