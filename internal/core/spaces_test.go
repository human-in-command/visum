// Tests of the spaces and accounts read from the configuration, ported from the Python tests of
// `assistant/noyau/espaces.py`: the single-connector fallback, the multi-space sections, the closed lists,
// the account an item came through, and the CLI filters.
package core

import (
	"testing"
)

func TestReadSpacesSingleConnectorFallback(t *testing.T) {
	f := DefaultINI(SystemLinux)
	sa, err := ReadSpaces(f)
	if err != nil {
		t.Fatalf("read spaces: %v", err)
	}
	if len(sa.Spaces) != 1 || sa.Spaces[0].Slug != "defaut" || sa.Spaces[0].Category != "pro" {
		t.Errorf("implicit space: %+v", sa.Spaces)
	}
	if len(sa.Accounts) != 1 || sa.Accounts[0].Slug != "m365" || sa.Accounts[0].SendMode != "direct" {
		t.Errorf("implicit m365 account: %+v", sa.Accounts)
	}
	f2 := mustParseINI(t, "[connecteurs]\nactifs = gmail, m365, gmail\n[gmail]\nagendas = cal-1\n")
	sa2, err := ReadSpaces(f2)
	if err != nil {
		t.Fatalf("read spaces: %v", err)
	}
	if len(sa2.Accounts) != 2 {
		t.Fatalf("duplicates are dropped: %+v", sa2.Accounts)
	}
	if sa2.Accounts[0].Slug != "gmail" || sa2.Accounts[0].Agendas != "cal-1" || sa2.Accounts[0].SendMode != "brouillon" {
		t.Errorf("gmail account: %+v", sa2.Accounts[0])
	}
}

func TestReadSpacesSectionsWin(t *testing.T) {
	f := mustParseINI(t, `
[espace.perso]
categorie = perso
nom = Maison
heure_debut = 9
heure_fin = 22
jours_ouvres_seulement = 0
[compte.acc-1]
espace = perso
provider = gmail
identifiant = someone@example.com
envoi_mode = brouillon
[compte.acc-2]
espace = undeclared
[compte.acc-3]
envoi_mode = direct
`)
	sa, err := ReadSpaces(f)
	if err != nil {
		t.Fatalf("read spaces: %v", err)
	}
	bySlug := map[string]Espace{}
	for _, e := range sa.Spaces {
		bySlug[e.Slug] = e
	}
	perso := bySlug["perso"]
	if perso.Category != "perso" || perso.Name != "Maison" || !perso.Active {
		t.Errorf("perso space: %+v", perso)
	}
	if perso.HourStart == nil || *perso.HourStart != 9 || perso.HourEnd == nil || *perso.HourEnd != 22 {
		t.Errorf("perso window overrides: %+v", perso)
	}
	if perso.WeekdaysOnly == nil || *perso.WeekdaysOnly {
		t.Errorf("perso weekdays override: %+v", perso.WeekdaysOnly)
	}
	if _, implicit := bySlug["undeclared"]; !implicit || bySlug["undeclared"].Category != "pro" {
		t.Errorf("an account's undeclared space is created pro: %+v", bySlug["undeclared"])
	}
	acc1 := sa.Accounts[0]
	if acc1.Provider != "gmail" || acc1.Identity != "someone@example.com" || acc1.SendMode != "brouillon" {
		t.Errorf("acc-1: %+v", acc1)
	}
	if sa.Accounts[2].Space != "defaut" || sa.Accounts[2].SendMode != "direct" {
		t.Errorf("acc-3 defaults: %+v", sa.Accounts[2])
	}
}

func TestReadSpacesClosedLists(t *testing.T) {
	if _, err := ReadSpaces(mustParseINI(t, "[espace.s]\ncategorie = work\n")); err == nil {
		t.Error("an unknown category was accepted")
	}
	if _, err := ReadSpaces(mustParseINI(t, "[compte.a]\nenvoi_mode = telepathy\n")); err == nil {
		t.Error("an unknown send mode was accepted")
	}
	if _, err := ReadSpaces(mustParseINI(t, "[espace.s]\nheure_debut = morning\n")); err == nil {
		t.Error("an unreadable hour was accepted")
	}
}

func TestToolFor(t *testing.T) {
	cases := map[[2]string]string{
		{"gmail", "agenda"}: "gcal", {"gmail", "mail"}: "gmail",
		{"m365", "conversation_mail"}: "outlook", {"m365", "agenda"}: "outlook_cal",
		{"m365", "chat"}: "teams", {"", ""}: "autre", {"imap", "mail"}: "imap",
	}
	for in, want := range cases {
		if got := ToolFor(in[0], in[1]); got != want {
			t.Errorf("ToolFor(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

func TestAccountFor(t *testing.T) {
	accounts := []Compte{
		{Slug: "acc-1", Provider: "gmail"},
		{Slug: "acc-2", Provider: "gmail"},
		{Slug: "acc-3", Provider: "m365"},
	}
	if c := AccountFor(accounts, "gmail", "acc-2"); c == nil || c.Slug != "acc-2" {
		t.Errorf("the slug wins: %+v", c)
	}
	if c := AccountFor(accounts, "m365", "acc-9"); c == nil || c.Slug != "acc-3" {
		t.Errorf("the only account of a provider wins: %+v", c)
	}
	if c := AccountFor(accounts, "gmail", ""); c != nil {
		t.Errorf("several accounts and no slug answer nothing: %+v", c)
	}
	if c := AccountFor(accounts, "imap", ""); c != nil {
		t.Errorf("no account answers nothing: %+v", c)
	}
}

func TestFilterAccounts(t *testing.T) {
	sa, err := ReadSpaces(mustParseINI(t, `
[espace.home]
categorie = perso
[espace.work]
[compte.acc-1]
espace = home
provider = gmail
identifiant = someone@example.com
[compte.acc-2]
espace = work
provider = m365
[compte.acc-3]
espace = work
provider = m365
actif = 0
`))
	if err != nil {
		t.Fatalf("read spaces: %v", err)
	}
	bySlug := map[string]Espace{}
	for _, e := range sa.Spaces {
		bySlug[e.Slug] = e
	}
	only := func(filter AccountFilter) []string {
		out := []string{}
		for _, c := range FilterAccounts(sa.Accounts, bySlug, filter, true) {
			out = append(out, c.Slug)
		}
		return out
	}
	if got := only(AccountFilter{}); len(got) != 2 || got[0] != "acc-1" || got[1] != "acc-2" {
		t.Errorf("active only: %v", got)
	}
	if got := only(AccountFilter{Space: "home"}); len(got) != 1 || got[0] != "acc-1" {
		t.Errorf("by space: %v", got)
	}
	if got := only(AccountFilter{Category: "perso"}); len(got) != 1 || got[0] != "acc-1" {
		t.Errorf("by category: %v", got)
	}
	if got := only(AccountFilter{Account: "someone@example.com"}); len(got) != 1 || got[0] != "acc-1" {
		t.Errorf("by identity: %v", got)
	}
	if got := only(AccountFilter{Tool: "gcal"}); len(got) != 1 || got[0] != "acc-1" {
		t.Errorf("by tool: %v", got)
	}
	if got := only(AccountFilter{Connector: "m365"}); len(got) != 1 || got[0] != "acc-2" {
		t.Errorf("by connector: %v", got)
	}
	if got := only(AccountFilter{Space: "WORK"}); len(got) != 1 || got[0] != "acc-2" {
		t.Errorf("filters fold case: %v", got)
	}
}

func TestCollectionWindow(t *testing.T) {
	start, end, weekdaysOnly, err := CollectionWindow(DefaultINI(SystemLinux))
	if err != nil || start != 8 || end != 20 || !weekdaysOnly {
		t.Errorf("defaults: %d-%d %v %v", start, end, weekdaysOnly, err)
	}
	f := mustParseINI(t, "["+CollectSection+"]\nheure_debut = 7\nheure_fin = 23\njours_ouvres_seulement = 0\n")
	start, end, weekdaysOnly, err = CollectionWindow(f)
	if err != nil || start != 7 || end != 23 || weekdaysOnly {
		t.Errorf("overrides: %d-%d %v %v", start, end, weekdaysOnly, err)
	}
	if _, _, _, err = CollectionWindow(mustParseINI(t, "["+CollectSection+"]\nheure_debut = dawn\n")); err == nil {
		t.Error("an unreadable hour is refused")
	}
}
