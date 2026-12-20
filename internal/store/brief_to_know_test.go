package store

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestBriefUsefulValueMarksTheHitsUncertain pins the shape of the `utile` object: the hits of the related search
// are always uncertain, each with its type, id, date and person, and an excerpt always (`_extrait`), cut short for the brief.
func TestBriefUsefulValueMarksTheHitsUncertain(t *testing.T) {
	date, person := "2026-10-01", "Camille Dupont"
	long := strings.Repeat("word ", 30)
	hits := []SearchResultItem{{Type: "message", ID: 7, Date: &date, Person: &person, Excerpt: &long}, {Type: "evenement", ID: 3}}
	raw, err := json.Marshal(briefUsefulValue(hits))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"incertain":true,"resultats":[` +
		`{"type":"message","id":7,"date":"2026-10-01","personne":"Camille Dupont","extrait":"` +
		strings.TrimSpace(strings.Repeat("word ", 16)) + `…"},` +
		`{"type":"evenement","id":3,"extrait":""}]}`
	if string(raw) != want {
		t.Fatalf("got %s\nwant %s", raw, want)
	}
}
