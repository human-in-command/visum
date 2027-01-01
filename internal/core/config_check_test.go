package core

import (
	"reflect"
	"strings"
	"testing"
)

func TestUnknownSettingsAcceptsEveryBuiltInAndDynamicSetting(t *testing.T) {
	//nolint:misspell // existing assistant.ini names
	valid := `[general]
language = fr
access_mode = open
[notification]
mode = command
wakeup_command = x
[bridge]
cmd = x
[space.perso]
name = Personal
category = personal
active = 1
start_hour = 9
checkpoint_times = 8:30
[account.mail-perso]
space = perso
provider = imap
identifier = me@example.org
send_mode = draft
calendars = *
checkpoint_days = mon-fri
[routing]
router = base
folders = ~/x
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
name = X
[account.a]
envoi_mod = direct
[whatever]
k = v
`
	got := UnknownSettings(bridgeConf(t, ini))
	want := []UnknownSetting{
		{Section: "notification", Key: "command", Suggestion: "[notification] wakeup_command"},
		{Section: "notification", Key: "wake_command", Suggestion: "[notification] wakeup_command"},
		{Section: "notification", Key: "comande_reveil", Suggestion: "[notification] wakeup_command"},
		{Section: "bridge", Key: "owner_chanel", Suggestion: "[bridge] owner_channel"},
		{Section: "notifcation", Suggestion: "[notification]"},
		{Section: "space.perso", Suggestion: "[space.perso]"},
		{Section: "account.a", Key: "envoi_mod", Suggestion: "[account.a] send_mode"},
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
		{Section: "notification", Key: "command", Suggestion: "[notification] wakeup_command"},
		{Section: "whatever", Key: "k"},
		{Section: "oops"},
	}, "/c/a.ini", tr)
	for i, want := range []string{"wakeup_command", "[whatever] k", "[oops]"} {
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
