package core

import (
	"strings"
	"testing"
)

func withDefaults(t *testing.T, text string) *INIFile {
	t.Helper()
	f := DefaultINI(SystemLinux)
	f.Overlay(mustParseINI(t, text))
	return f
}

func mustParseINI(t *testing.T, text string) *INIFile {
	t.Helper()
	f, err := ParseINI([]byte(text))
	if err != nil {
		t.Fatalf("parse INI: %v", err)
	}
	return f
}

func TestParseINIBasics(t *testing.T) {
	f := mustParseINI(t, "[General]\nFuseau = Europe/Paris\nlanguage: fr\n# comment\n; also a comment\n")
	if v, ok := f.Value("General", "fuseau"); !ok || v != "Europe/Paris" {
		t.Errorf("keys are lower-cased and `=`/`:` delimit: got %q, %v", v, ok)
	}
	if v, _ := f.Value("General", "LANGUAGE"); v != "fr" {
		t.Errorf("option lookup folds the case: got %q", v)
	}
	if len(f.Sections()) != 1 || f.Sections()[0] != "General" {
		t.Errorf("section names keep their case: %v", f.Sections())
	}
}

func TestParseINIFirstDelimiterWins(t *testing.T) {
	f := mustParseINI(t, "[bridge]\ncmd: term --timeout=5\nurl = https://example.com/?a=b\n")
	if v := f.Opt("bridge", "cmd"); v != "term --timeout=5" {
		t.Errorf("a value may hold `=` after a `:` delimiter: %q", v)
	}
	if v := f.Opt("bridge", "url"); v != "https://example.com/?a=b" {
		t.Errorf("a value may hold `=` after an `=` delimiter: %q", v)
	}
}

func TestParseINIContinuationAndRefusals(t *testing.T) {
	f := mustParseINI(t, "[mail]\nnever_write = a@example.com\n\tb@example.com\n")
	if v := f.Opt("mail", "never_write"); v != "a@example.com\nb@example.com" {
		t.Errorf("indented lines continue the value: %q", v)
	}
	for _, bad := range []string{
		"key = 1\n",
		"[a]\nk = 1\nk = 2\n",
		"[a]\n[x\n",
		"[a]\nnot an option\n",
	} {
		if _, err := ParseINI([]byte(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err := ParseINI([]byte("[a]\n[a]\n")); err == nil {
		t.Error("a repeated section was accepted")
	}
}

func TestINIMutationKeepsOrder(t *testing.T) {
	f := mustParseINI(t, "[a]\nx = 1\ny = 2\n")
	if err := f.Set("a", "Z", "3"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if keys := f.Section("a"); len(keys) != 3 || keys["z"] != "3" {
		t.Errorf("set lower-cases the key: %v", keys)
	}
	if !f.Delete("a", "x") || f.Delete("a", "x") {
		t.Error("delete reports whether the option was there")
	}
	clone := f.Clone()
	_ = clone.Set("a", "y", "9")
	if f.Opt("a", "y") != "2" {
		t.Error("clone is not independent")
	}
}

func TestRetiredSettingsAreRefusedNeverRead(t *testing.T) {
	f := mustParseINI(t, "[general]\nlang = fr\n[notification]\nbridge_cmd = x\nmode = commande\n")
	got := FindRetiredSettings(f)
	want := []string{
		"[general] lang -> [general] language",
		"[notification] bridge_cmd -> [bridge] cmd",
		"[notification] mode = commande -> [notification] mode = command",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("retired settings: got %v, want %v", got, want)
	}
	ok := mustParseINI(t, "[notification]\nmode = notes\n")
	if retired := FindRetiredSettings(ok); len(retired) != 0 {
		t.Errorf("a kept value is not a retired one: %v", retired)
	}
	kept := mustParseINI(t, "[notification]\nmode = command\n")
	if retired := FindRetiredSettings(kept); len(retired) != 0 {
		t.Errorf("the replacement value is not refused: %v", retired)
	}
}

func TestDefaultINIPerSystem(t *testing.T) {
	linux := DefaultINI(SystemLinux)
	if v := linux.Opt("search", "active"); v != "1" {
		t.Errorf("semantic search is on under Linux: %q", v)
	}
	if v := linux.Opt("database", "path"); v != "~/.local/state/assistant/assistant.db" {
		t.Errorf("POSIX base path is the historical string: %q", v)
	}
	windows := DefaultINI(SystemWindows)
	if v := windows.Opt("search", "active"); v != "0" {
		t.Errorf("semantic search is cut under Windows: %q", v)
	}
	if v := windows.Opt("database", "path"); v != "" {
		t.Errorf("windows base path without env is empty, never drive-relative: %q", v)
	}
	if v := windows.Opt(CollectSection, "start_hour"); v != "8" {
		t.Errorf("collection defaults: %q", v)
	}
	winWithEnv := DefaultINIWithEnv(SystemWindows, map[string]string{"LOCALAPPDATA": `C:\Users\100%\AppData\Local`}, "")
	if v := winWithEnv.Opt("database", "path"); v != `C:\Users\100%\AppData\Local\assistant\assistant.db` {
		t.Errorf("windows base path with env: %q", v)
	}
	winFallback := DefaultINIWithEnv(SystemWindows, map[string]string{"USERPROFILE": `D:\Users\dana`}, "")
	if v := winFallback.Opt("database", "path"); v != `D:\Users\dana\AppData\Local\assistant\assistant.db` {
		t.Errorf("windows base path with USERPROFILE fallback: %q", v)
	}
}

func TestDemoINIIsIsolated(t *testing.T) {
	demo := DemoINI("fr", "Europe/Paris")
	if v := demo.Opt("connector", "module"); v != "demo" {
		t.Errorf("demo connector: %q", v)
	}
	if v := demo.Opt("connectors", "active"); v != "" {
		t.Errorf("no active provider is carried over: %q", v)
	}
	if v := demo.Opt("search", "active"); v != "0" {
		t.Errorf("semantic search is cut in the trial base: %q", v)
	}
	if demo.HasSection("space.perso") || demo.HasSection("account.acc-1") {
		t.Errorf("the demo configuration holds sections of its own: %v", demo.Sections())
	}
	if v := demo.Opt("bridge", "cmd"); v != "" {
		t.Errorf("no bridge of the workstation is carried over: %q", v)
	}
	if v := demo.Opt("general", "language"); v != "fr" {
		t.Errorf("the chosen language stays: %q", v)
	}
}
