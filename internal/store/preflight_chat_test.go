package store

import "testing"

func TestAnyNonOwnerMail(t *testing.T) {
	owner := map[string]bool{"owner@example.org": true}
	for _, c := range []struct {
		name  string
		mails []string
		want  bool
	}{
		{"no unattached member", nil, false},
		{"owner address, whatever its case", []string{"Owner@Example.org"}, false},
		{"member without a mail nor an account", []string{""}, true},
		{"somebody else beside the owner", []string{"owner@example.org", "other@example.org"}, true},
	} {
		if got := anyNonOwnerMail(c.mails, owner); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
