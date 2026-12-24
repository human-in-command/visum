package core

import "testing"

func TestSameBody(t *testing.T) {
	cases := []struct {
		stored, reread string
		want           bool
	}{
		{"Hello there", "Hello there", true},
		{"Hello there", "Hello  there", true},
		{"", "", true},
		{"Hello", "Hello\nworld", false},
		{"Hello\nworld", "Hello\nworld", true},
		{"Hello\nworld", "Hello world", false},
		{"- one - two", "- one\n- two", true},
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
		{"- one\n- two", "one two"},
	}
	for _, c := range cases {
		if got := flatBody(c.text); got != c.want {
			t.Errorf("flatBody(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}
