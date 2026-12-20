package store

import (
	"encoding/json"
	"testing"
)

// TestBriefUsefulValueMarksTheHitsUncertain pins the shape of the `utile` object: the hits of the related search
// are always uncertain, each with its type, id, date and person, and the excerpt only when there is one.
func TestBriefUsefulValueMarksTheHitsUncertain(t *testing.T) {
	date, person := "2026-10-01", "Camille Dupont"
	hits := []SearchResultItem{{Type: "message", ID: 7, Date: &date, Person: &person}, {Type: "evenement", ID: 3}}
	raw, err := json.Marshal(briefUsefulValue(hits))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"incertain":true,"resultats":[` +
		`{"type":"message","id":7,"date":"2026-10-01","personne":"Camille Dupont"},` +
		`{"type":"evenement","id":3}]}`
	if string(raw) != want {
		t.Fatalf("got %s\nwant %s", raw, want)
	}
}
