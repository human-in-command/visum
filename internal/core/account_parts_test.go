// The keys of the parts of an account. Pure: texts in, levels out.

package core

import (
	"strings"
	"testing"
)

func partsFile(t *testing.T, text string) *INIFile {
	t.Helper()
	f, err := ParseINI([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestAccountPartsAreReadAndAbsentOnesStayEmpty(t *testing.T) {
	spaces, err := ReadSpaces(partsFile(t, "[compte.alpha]\nprovider = m365\nmail = Draft\nchat = off\n"+
		"[compte.beta]\nprovider = gmail\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := spaces.Accounts[0].Parts, (AccountParts{Mail: LevelDraft, Chat: LevelOff}); got != want {
		t.Errorf("alpha: %+v, want %+v", got, want)
	}
	if spaces.Accounts[1].Parts.Chosen() {
		t.Errorf("beta chose nothing: %+v", spaces.Accounts[1].Parts)
	}
}

func TestAccountPartsRefuseWhatDoesNotExist(t *testing.T) {
	for _, one := range []struct{ name, text, key string }{
		{"unknown value", "provider = m365\nmail = write\n", "[compte.alpha] mail"},
		{"empty value", "provider = m365\ncalendar =\n", "[compte.alpha] calendar"},
		{"connector without levels", "provider = gmail\nmail = read\n", "[compte.alpha] mail"},
		{"part the connector lacks", "provider = imap\nchat = off\n", "[compte.alpha] chat"},
	} {
		f := partsFile(t, "[compte.alpha]\n"+one.text)
		spaces, err := ReadSpaces(f)
		if err != nil {
			t.Fatalf("%s: the other connectors go on: %v", one.name, err)
		}
		_, err = ProviderParts(f, spaces.Accounts[0].Provider)
		if err == nil || !strings.Contains(err.Error(), one.key) {
			t.Errorf("%s: error %v does not name %s", one.name, err, one.key)
		}
	}
}

func TestLevelsAllow(t *testing.T) {
	draft := AccountParts{Mail: LevelDraft}
	for _, one := range []struct {
		parts AccountParts
		part  Part
		need  PartLevel
		want  bool
	}{
		{draft, PartMail, LevelRead, true},
		{draft, PartMail, LevelDraft, true},
		{draft, PartMail, LevelSend, false},
		{draft, PartChat, LevelSend, true}, // no key: nothing is restricted
		{AccountParts{Calendar: LevelRead}, PartCalendar, LevelWrite, false},
		{AccountParts{Chat: LevelOff}, PartChat, LevelRead, false},
		{draft, PartMail, LevelWrite, false}, // not a level of mail
		{AccountParts{Mail: "bogus"}, PartMail, LevelRead, false},
	} {
		if got := one.parts.Allows(one.part, one.need); got != one.want {
			t.Errorf("%+v allows %s %s = %v", one.parts, one.part, one.need, got)
		}
	}
}

func TestAccountsSharingAConnectionHoldTheNarrowestLevel(t *testing.T) {
	f := partsFile(t, "[compte.alpha]\nprovider = m365\nmail = send\nchat = read\n"+
		"[compte.beta]\nprovider = m365\nmail = read\n[compte.gamma]\nprovider = m365\n")
	got, err := ProviderParts(f, "m365")
	if err != nil {
		t.Fatal(err)
	}
	if want := (AccountParts{Mail: LevelRead, Chat: LevelRead}); got != want {
		t.Fatalf("%+v, want %+v", got, want)
	}
	warnings := DifferingPartsWarnings(f, "assistant.ini", englishTranslator(t))
	if len(warnings) != 1 {
		t.Fatalf("one warning for the connector: %v", warnings)
	}
}

func TestTheOrderOfTheAccountsNeverWidensALevel(t *testing.T) {
	wide := "provider = m365\nmail = send\ncalendar = write\nchat = send\n"
	narrow := "provider = m365\nmail = off\ncalendar = read\nchat = off\n"
	want := AccountParts{Mail: LevelOff, Calendar: LevelRead, Chat: LevelOff}
	for _, ini := range []string{
		"[compte.alpha]\n" + wide + "[compte.beta]\n" + narrow,
		"[compte.alpha]\n" + narrow + "[compte.beta]\n" + wide,
	} {
		got, err := ProviderParts(partsFile(t, ini), "m365")
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%+v, want %+v for %q", got, want, ini)
		}
	}
}

func TestAccountsSayingTheSameGiveNoWarning(t *testing.T) {
	f := partsFile(t, "[compte.alpha]\nprovider = m365\nmail = read\n[compte.beta]\nprovider = m365\nmail = read\n")
	if warnings := DifferingPartsWarnings(f, "assistant.ini", englishTranslator(t)); len(warnings) != 0 {
		t.Fatal(warnings)
	}
}

func englishTranslator(t *testing.T) *Translator {
	t.Helper()
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	return tr
}
