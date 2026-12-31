package core

import "testing"

func TestShownMailTitle(t *testing.T) {
	for _, c := range []struct {
		title    string
		readable []string
		want     string
	}{
		{"Budget", nil, NeutralMailTitle},
		{"Budget", []string{"", "  "}, NeutralMailTitle},
		{"Budget", []string{"Lunch", "Later"}, "Lunch"},
		{"Budget", []string{"", "Re: Lunch"}, "Re: Lunch"},
		{"Budget  2027", []string{"Lunch", "RE: TR: budget 2027"}, "Budget  2027"},
		{"Fwd: Budget", []string{"FW : BUDGET"}, "Fwd: Budget"},
		{"Budget", []string{"Budget review"}, "Budget review"},
	} {
		if got := ShownMailTitle(c.title, c.readable); got != c.want {
			t.Errorf("title %q over %q: %q, want %q", c.title, c.readable, got, c.want)
		}
	}
}
