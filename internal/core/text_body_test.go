// Pure tests of `SameBody` (`meme_corps` of `assistant/noyau/texte.py`): a stored flat body matches
// the flat form of its reread, a stored lineated body matches itself only, and dashes kept by a
// plain-text body match the flat form that keeps them.

package core

import "testing"

func TestSameBody(t *testing.T) {
	cases := []struct {
		stored, reread string
		want           bool
	}{
		{"Hello there", "Hello there", true},
		{"Hello there", "Hello  there", true},  // the reread carries a double space: both flat
		{"", "", true},                         // both empty
		{"Hello", "Hello\nworld", false},       // stored has no newline: the reread cannot gain one and match
		{"Hello\nworld", "Hello\nworld", true}, // a lineated body matches itself
		{"Hello\nworld", "Hello world", false}, // ... and only itself
		{"- one - two", "- one\n- two", true},  // a flat stored body with bullets: the bullets leave in the flat reread
		{"one two", "one two", true},
	}
	for _, c := range cases {
		if got := SameBody(c.stored, c.reread); got != c.want {
			t.Errorf("SameBody(%q, %q) = %v, want %v", c.stored, c.reread, got, c.want)
		}
	}
}

func TestFlatBody(t *testing.T) {
	cases := []struct {
		text, want string
	}{
		{"", ""},
		{"  hello   world  ", "hello world"},
		{"- one\n- two", "one two"}, // every headed line loses its dash, blanks folded
	}
	for _, c := range cases {
		if got := flatBody(c.text); got != c.want {
			t.Errorf("flatBody(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}
