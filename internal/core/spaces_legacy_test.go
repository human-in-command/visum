package core

import (
	"strings"
	"testing"
)

// Pure: a parsed configuration in, named values out. A section without `provider` is the legacy reading.

func TestAccountWithoutProviderIsTheLegacyConnector(t *testing.T) {
	spaces, err := ReadSpaces(mustParseINI(t, "[compte.perso]\nidentifiant = a@example.test\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(spaces.Accounts) != 1 || spaces.Accounts[0].Provider != LegacyConnector {
		t.Fatalf("accounts = %+v, want one read as %q", spaces.Accounts, LegacyConnector)
	}
}

func TestAccountWithAProviderIsReadAsItsProvider(t *testing.T) {
	spaces, err := ReadSpaces(mustParseINI(t, "[compte.perso]\nprovider = imap\nidentifiant = a@example.test\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := spaces.Accounts[0].Provider; got != "imap" {
		t.Fatalf("provider = %q, want imap", got)
	}
}

func TestLegacyProviderWarningsNameEachSectionWithoutProvider(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	conf := mustParseINI(t, "[compte.perso]\nidentifiant = a@example.test\n\n[compte.pro]\nprovider = gmail\n\n[compte.labo]\nprovider =\n")
	warnings := LegacyProviderWarnings(conf, "assistant.ini", tr)
	if len(warnings) != 2 {
		t.Fatalf("warnings = %v, want one for perso and one for labo", warnings)
	}
	if !strings.Contains(warnings[0], "perso") || !strings.Contains(warnings[1], "labo") {
		t.Errorf("warnings = %v, want them to name perso then labo", warnings)
	}
	for _, w := range warnings {
		if strings.Contains(w, "pro]") {
			t.Errorf("a section that names its provider was warned about: %q", w)
		}
	}
	if got := LegacyProviderWarnings(nil, "assistant.ini", tr); len(got) != 0 {
		t.Errorf("a missing configuration gave warnings %v", got)
	}
}

func TestCalendarsOfKeepsTheGmailSettingForGmailAccountsOnly(t *testing.T) {
	cases := []struct {
		name    string
		account Compte
		legacy  string
		want    string
	}{
		{"an account's own agendas", Compte{Provider: "gmail", Agendas: "work"}, "*", "work"},
		{"a gmail account inherits the legacy setting", Compte{Provider: "gmail"}, "home", "home"},
		{"a microsoft 365 account does not", Compte{Provider: "m365"}, "home", "*"},
		{"a connector without agendas reads every calendar", Compte{Provider: "imap"}, "home", "*"},
	}
	for _, c := range cases {
		if got := CalendarsOf(c.account, c.legacy); got != c.want {
			t.Errorf("%s: CalendarsOf = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSendModeDefaultComesFromTheCatalog(t *testing.T) {
	spaces, err := ReadSpaces(mustParseINI(t, "[compte.a]\nprovider = m365\n\n[compte.b]\nprovider = gmail\n\n[compte.c]\nprovider = imap\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a": "direct", "b": "brouillon", "c": "brouillon"}
	for _, acct := range spaces.Accounts {
		if acct.SendMode != want[acct.Slug] {
			t.Errorf("account %s: send mode %q, want %q", acct.Slug, acct.SendMode, want[acct.Slug])
		}
	}
}
