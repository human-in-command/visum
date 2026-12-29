package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestChooseReactionRoute(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	accounts := []core.Compte{
		{Slug: "work", Provider: "m365", Active: true},
		{Slug: "phone", Provider: "whatsapp", Active: true},
		{Slug: "other", Provider: "gmail", Active: true},
		{Slug: "second", Provider: "gmail", Active: true},
	}
	cases := []struct {
		name                   string
		trial                  bool
		system, slug, provider string
		wantProvider, wantSlug string
		wantError              bool
	}{
		{name: "channel of a second account", system: "whatsapp", slug: "phone", provider: "whatsapp",
			wantProvider: "whatsapp", wantSlug: "phone"},
		{name: "channel of the first account", system: "m365", slug: "work", provider: "m365",
			wantProvider: "m365", wantSlug: "work"},
		{name: "no stored account, one of the system", system: "whatsapp", wantProvider: "whatsapp", wantSlug: "phone"},
		{name: "no system, stored provider", slug: "phone", provider: "whatsapp", wantProvider: "whatsapp", wantSlug: "phone"},
		{name: "nothing stored, active connector", wantProvider: "m365", wantSlug: "work"},
		{name: "ambiguous account still names the system", system: "gmail", wantProvider: "gmail", wantError: true},
		{name: "unknown system still names it", system: "teams", wantProvider: "teams", wantError: true},
		{name: "trial database keeps the demo connector", trial: true, system: "whatsapp", slug: "phone",
			provider: "whatsapp", wantProvider: "demo"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := chooseReactionRoute(accounts, c.trial, c.system, c.slug, c.provider, "m365", tr)
			if (err != nil) != c.wantError {
				t.Fatalf("error = %v, want error %v", err, c.wantError)
			}
			slug := ""
			if got.Account != nil {
				slug = got.Account.Slug
			}
			if got.Provider != c.wantProvider || slug != c.wantSlug {
				t.Fatalf("route = %s/%s, want %s/%s", got.Provider, slug, c.wantProvider, c.wantSlug)
			}
		})
	}
}

func TestReactionNamesSystem(t *testing.T) {
	for _, system := range []string{"whatsapp", "m365", "demo"} {
		if !reactionNamesSystem(system) {
			t.Errorf("reactionNamesSystem(%q) = false, want true", system)
		}
	}
	for _, system := range []string{"gmessages", "gmail"} {
		if reactionNamesSystem(system) {
			t.Errorf("reactionNamesSystem(%q) = true, want false", system)
		}
	}
}
