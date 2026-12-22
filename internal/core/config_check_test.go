package core

import (
	"reflect"
	"strings"
	"testing"
)

func TestUnknownSettingsAcceptsEveryBuiltInAndDynamicSetting(t *testing.T) {
	//nolint:misspell // existing assistant.ini names
	valid := `[general]
langue = fr
access_mode = open
[notification]
mode = command
commande_reveil = x
[bridge]
cmd = x
[espace.perso]
nom = Personal
categorie = perso
actif = 1
heure_debut = 9
checkpoint_times = 8:30
[compte.mail-perso]
espace = perso
provider = imap
identifiant = me@example.org
envoi_mode = brouillon
agendas = *
checkpoint_days = mon-fri
[routage]
routeur = base
dossiers = ~/x
[welcome]
extra_file = x
`
	if got := UnknownSettings(bridgeConf(t, valid)); len(got) != 0 {
		t.Errorf("a valid file must give no warning: %+v", got)
	}
	for _, f := range []*INIFile{DefaultINI(SystemLinux), DefaultINI(SystemWindows), DemoINI("en", "")} {
		if got := UnknownSettings(f); len(got) != 0 {
			t.Errorf("the built-in configuration must give no warning: %+v", got)
		}
	}
}

func TestUnknownSettingsNamesTheKnownKeyMeant(t *testing.T) {
	ini := `[notification]
command = x
wake_command = x
comande_reveil = x
mode = bridge
[bridge]
cmd = y
owner_chanel = 1
[notifcation]
a = b
[space.perso]
nom = X
[compte.a]
envoi_mod = direct
[whatever]
k = v
`
	got := UnknownSettings(bridgeConf(t, ini))
	want := []UnknownSetting{
		{Section: "notification", Key: "command", Suggestion: "[notification] commande_reveil"},
		{Section: "notification", Key: "wake_command", Suggestion: "[notification] commande_reveil"},
		{Section: "notification", Key: "comande_reveil", Suggestion: "[notification] commande_reveil"},
		{Section: "bridge", Key: "owner_chanel", Suggestion: "[bridge] owner_channel"},
		{Section: "notifcation", Suggestion: "[notification]"},
		{Section: "space.perso", Suggestion: "[espace.perso]"},
		{Section: "compte.a", Key: "envoi_mod", Suggestion: "[compte.a] envoi_mode"},
		{Section: "whatever"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestUnknownSettingWarningsWordTheFindings(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	lines := UnknownSettingWarnings([]UnknownSetting{
		{Section: "notification", Key: "command", Suggestion: "[notification] commande_reveil"},
		{Section: "whatever", Key: "k"},
		{Section: "oops"},
	}, "/c/a.ini", tr)
	for i, want := range []string{"commande_reveil", "[whatever] k", "[oops]"} {
		if !strings.Contains(lines[i], want) || !strings.Contains(lines[i], "/c/a.ini") {
			t.Errorf("line %d %q misses %q or the path", i, lines[i], want)
		}
	}
}

func TestEditDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"", "abc", 3}, {"abc", "abc", 0}, {"kitten", "sitting", 3}, {"é", "e", 1}} {
		if got := editDistance(c.a, c.b); got != c.want {
			t.Errorf("%q %q: %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
