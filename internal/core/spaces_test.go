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
	f2 := mustParseINI(t, "[connectors]\nactive = gmail, m365, gmail\n[gmail]\ncalendars = cal-1\n")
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
[space.perso]
category = personal
name = Maison
start_hour = 9
end_hour = 22
working_days_only = 0
[account.acc-1]
space = perso
provider = gmail
identifier = someone@example.com
send_mode = draft
[account.acc-2]
space = undeclared
[account.acc-3]
send_mode = direct
`)
	StoredValues(f)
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
	if _, err := ReadSpaces(mustParseINI(t, "[space.s]\ncategory = work\n")); err == nil {
		t.Error("an unknown category was accepted")
	}
	if _, err := ReadSpaces(mustParseINI(t, "[account.a]\nsend_mode = telepathy\n")); err == nil {
		t.Error("an unknown send mode was accepted")
	}
	if _, err := ReadSpaces(mustParseINI(t, "[space.s]\nstart_hour = morning\n")); err == nil {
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
	f := mustParseINI(t, `
[space.home]
category = personal
[space.work]
[account.acc-1]
space = home
provider = gmail
identifier = someone@example.com
[account.acc-2]
space = work
provider = m365
[account.acc-3]
space = work
provider = m365
active = 0
`)
	StoredValues(f)
	sa, err := ReadSpaces(f)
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
	f := mustParseINI(t, "["+CollectSection+"]\nstart_hour = 7\nend_hour = 23\nworking_days_only = 0\n")
	start, end, weekdaysOnly, err = CollectionWindow(f)
	if err != nil || start != 7 || end != 23 || weekdaysOnly {
		t.Errorf("overrides: %d-%d %v %v", start, end, weekdaysOnly, err)
	}
	if _, _, _, err = CollectionWindow(mustParseINI(t, "["+CollectSection+"]\nstart_hour = dawn\n")); err == nil {
		t.Error("an unreadable hour is refused")
	}
}

func TestResolveSpaceRef(t *testing.T) {
	spaces := []SpaceRecord{
		{ID: 1, Slug: "pro", Name: "Work", Category: "pro", Active: true},
		{ID: 2, Slug: "perso", Name: "Personal", Category: "perso", Active: true},
		{ID: 3, Slug: "dup-a", Name: "Shared", Category: "autre", Active: true},
		{ID: 4, Slug: "dup-b", Name: "Shared", Category: "autre", Active: true},
		{ID: 5, Slug: "work", Name: "Cabinet", Category: "pro", Active: true},
		{ID: 6, Slug: "42", Name: "Numeric Slug", Category: "pro", Active: false},
	}
	cases := []struct {
		name    string
		ref     string
		wantIDs []int64
	}{
		{"numeric id", "1", []int64{1}},
		{"exact slug", "perso", []int64{2}},
		{"case-insensitive slug", "PRO", []int64{1}},
		{"case-insensitive name", "personal", []int64{2}},
		{"slug wins over another space name", "work", []int64{5}},
		{"ambiguous name", "shared", []int64{3, 4}},
		{"numeric slug fallback when no id matches", "42", []int64{6}},
		{"unknown ref", "unknown", nil},
		{"blank ref", "   ", nil},
	}
	for _, c := range cases {
		got := ResolveSpaceRef(spaces, c.ref)
		if len(got) != len(c.wantIDs) {
			t.Errorf("%s (%q): got %+v, want ids %v", c.name, c.ref, got, c.wantIDs)
			continue
		}
		for i, wantID := range c.wantIDs {
			if got[i].ID != wantID {
				t.Errorf("%s (%q): got[%d].ID = %d, want %d", c.name, c.ref, i, got[i].ID, wantID)
			}
		}
	}
}

func TestHasActiveSpace(t *testing.T) {
	spaces := []Espace{
		{Slug: "pro", Name: "Work", Category: "pro", Active: true},
		{Slug: "old", Name: "Paused", Category: "pro", Active: false},
	}
	for _, ref := range []string{"pro", "PRO", "work", "Work"} {
		if !HasActiveSpace(spaces, ref) {
			t.Errorf("HasActiveSpace(%q) = false, want true", ref)
		}
	}
	for _, ref := range []string{"old", "Paused", "unknown", "  ", ""} {
		if HasActiveSpace(spaces, ref) {
			t.Errorf("HasActiveSpace(%q) = true, want false", ref)
		}
	}
}

func TestReadSpacesEdgeCases(t *testing.T) {
	f := mustParseINI(t, `
[space.]
category = work
[space.team]
category = work
name = Team
working_days_only = 1
[account.]
provider = gmail
[account.custom]
space = ops
provider = imap
send_mode =
`)
	StoredValues(f)
	sa, err := ReadSpaces(f)
	if err != nil {
		t.Fatalf("read spaces: %v", err)
	}
	if len(sa.Spaces) != 2 {
		t.Fatalf("spaces = %+v, want team and ops", sa.Spaces)
	}
	if sa.Spaces[0].Slug != "team" || sa.Spaces[0].Name != "Team" || sa.Spaces[0].WeekdaysOnly == nil || !*sa.Spaces[0].WeekdaysOnly {
		t.Errorf("team space = %+v", sa.Spaces[0])
	}
	if sa.Spaces[1].Slug != "ops" || sa.Spaces[1].Name != "Ops" || sa.Spaces[1].Category != "pro" {
		t.Errorf("implicit ops space = %+v", sa.Spaces[1])
	}
	if len(sa.Accounts) != 1 || sa.Accounts[0].Slug != "custom" || sa.Accounts[0].SendMode != "brouillon" {
		t.Errorf("accounts = %+v", sa.Accounts)
	}
	if _, err := ReadSpaces(mustParseINI(t, "[space.s]\ncategory = nope\n")); err == nil || err.Error() == "" {
		t.Error("expected unknown category error")
	}
	if _, err := ReadSpaces(mustParseINI(t, "[account.a]\nsend_mode = nope\n")); err == nil || err.Error() == "" {
		t.Error("expected unknown send mode error")
	}
}
