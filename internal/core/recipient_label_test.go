package core

import "testing"

func TestRecipientLabel(t *testing.T) {
	for _, c := range []struct{ name, address, want string }{
		{"Robin Alder", "robin@example.test", "Robin Alder <robin@example.test>"},
		{"", "robin@example.test", "robin@example.test"},
		{"Robin@Example.test", "robin@example.test", "robin@example.test"},
		{"Robin Alder", "", "Robin Alder"},
		{"", "", ""},
	} {
		if got := RecipientLabel(c.name, c.address); got != c.want {
			t.Errorf("RecipientLabel(%q, %q) = %q, want %q", c.name, c.address, got, c.want)
		}
	}
}
