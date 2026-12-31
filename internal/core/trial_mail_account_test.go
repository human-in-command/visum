package core

import "testing"

func TestTrialMailAccount(t *testing.T) {
	trial := Compte{Slug: "trial", Space: "work", Provider: "demo", Active: true}
	second := Compte{Slug: "second", Space: "work", Provider: "demo", Active: true}
	real := Compte{Slug: "real", Space: "work", Provider: "m365", Active: true}
	off := Compte{Slug: "off", Space: "work", Provider: "demo"}
	closed := Compte{Slug: "closed", Space: "old", Provider: "demo", Active: true}
	spaces := []Espace{{Slug: "work", Active: true}, {Slug: "old"}}
	for name, c := range map[string]struct {
		accounts []Compte
		want     string
	}{
		"the first active account":            {[]Compte{off, closed, trial, second}, "trial"},
		"a real account first is never taken": {[]Compte{real, trial}, ""},
		"no active account":                   {[]Compte{off, closed}, ""},
		"no account at all":                   {nil, ""},
	} {
		got := ""
		if account := TrialMailAccount(SpaceAccounts{Spaces: spaces, Accounts: c.accounts}, "demo"); account != nil {
			got = account.Slug
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}
