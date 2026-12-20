package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// requireNativeHelp runs one help line and answers it is native: exit 0, plain usage, no Python
// hand-over and nothing on stderr.
func requireNativeHelp(t *testing.T, argv ...string) {
	t.Helper()
	delegatedArgv = nil
	stdout, stderr, code := call(t, argv...)
	if code != exitOK {
		t.Fatalf("%v: exit %d stdout %q stderr %q", argv, code, stdout, stderr)
	}
	if stderr != "" {
		t.Fatalf("%v: stderr %q", argv, stderr)
	}
	if len(delegatedArgv) != 0 {
		t.Fatalf("%v must not delegate to Python, got %v", argv, delegatedArgv)
	}
	if !strings.HasPrefix(stdout, "usage: visum ") || !strings.Contains(stdout, "-h, --help") {
		t.Fatalf("%v: unexpected help: %q", argv, stdout)
	}
}

func TestNativeHelpExitZeroWithoutDelegation(t *testing.T) {
	for _, argv := range [][]string{
		{"--help"},
		{"-h"},
		{"--json", "--help"},
		{"state", "--help"},
		{"state", "-h"},
		{"brief", "--help"},
		{"to-handle", "--help"},
		{"welcome", "--help"},
		{"rule", "--help"},
		{"rule", "-h"},
		{"rule", "add", "--help"},
		{"rule", "show", "--help"},
		{"wakeup", "--help"},
		{"wakeup", "show", "--help"},
		{"wakeup", "close", "--help"},
		{"wakeup", "incoming", "--help"},
		{"wakeup", "pace", "--help"},
		{"wakeup", "pace", "list", "--help"},
		{"setting", "--help"},
		{"setting", "list", "--help"},
		{"setting", "set", "--help"},
		{"checkpoint", "list", "--help"},
		{"checkpoint", "close", "--help"},
		{"search", "--help"},
		{"--db", "PATH", "rule", "--help"},
		{"rule", "--json", "--help"},
		{"state", "--json", "--help"},
	} {
		t.Run(strings.Join(argv, " "), func(t *testing.T) {
			requireNativeHelp(t, argv...)
		})
	}
}

func TestNativeHelpContent(t *testing.T) {
	tests := []struct {
		name  string
		argv  []string
		wants []string
	}{
		{"state", []string{"state", "--help"}, []string{"application status"}},
		{"brief", []string{"brief", "--help"}, []string{"--today", "--meeting", "--about"}},
		{"to-handle", []string{"to-handle", "--help"}, []string{"--why", "--awaiting-reply", "--checkpoint"}},
		{"welcome", []string{"welcome", "--help"}, []string{"--short"}},
		{"rule group", []string{"rule", "--help"}, []string{"add", "attach", "confirm", "list", "remove", "show"}},
		{"rule add", []string{"rule", "add", "--help"}, []string{"--moment", "--approval", "the rule, one sentence"}},
		{"wakeup group", []string{"wakeup", "--help"}, []string{"show", "close", "incoming", "list", "pace"}},
		// Python itself has no help text for the number positional: the catalogue may stay empty.
		{"wakeup show", []string{"wakeup", "show", "--help"}, []string{"--full-rules", "number"}},
		{"setting group", []string{"setting", "--help"}, []string{"list", "reset", "set"}},
		{"checkpoint list", []string{"checkpoint", "list", "--help"}, []string{"usage: visum checkpoint list"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requireNativeHelp(t, test.argv...)
			stdout, _, _ := call(t, test.argv...)
			for _, want := range test.wants {
				if !strings.Contains(stdout, want) {
					t.Errorf("%v: output misses %q:\n%s", test.argv, want, stdout)
				}
			}
		})
	}
}

func TestNativeHelpDoesNotOpenTheDatabase(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "visum.db")
	t.Setenv("HOME", dir)
	t.Setenv("ASSISTANT_CONF", filepath.Join(dir, "absent", "visum.ini"))
	t.Setenv("ASSISTANT_DB", dbPath)
	t.Setenv("VISUM_LANG", "en")
	for _, argv := range [][]string{
		{"state", "--help"},
		{"brief", "--help"},
		{"to-handle", "--help"},
		{"welcome", "--help"},
		{"rule", "add", "--help"},
		{"wakeup", "show", "--help"},
		{"setting", "list", "--help"},
		{"checkpoint", "list", "--help"},
	} {
		requireNativeHelp(t, argv...)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Errorf("help opened the database: %v", err)
	}
}

// TestRouteHelpIsNative covers the bare route read, whose external-router fallback must not
// apply when no external router is configured.
func TestRouteHelpIsNative(t *testing.T) {
	settingEnv(t)
	requireNativeHelp(t, "route", "--help")
	stdout, _, _ := call(t, "route", "--help")
	for _, want := range []string{"--person", "--topic", "--message", "--text"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("route help misses %q:\n%s", want, stdout)
		}
	}
}

// TestUndeclaredHelpStillDelegates locks the fallback: a non-native verb whose declaration is not
// filled yet keeps its Python help.
func TestUndeclaredHelpStillDelegates(t *testing.T) {
	delegatedArgv = nil
	stdout, _, code := call(t, "preflight", "open", "--help")
	if code != 42 {
		t.Fatalf("undeclared help must delegate, exit %d stdout %q", code, stdout)
	}
	if len(delegatedArgv) != 3 || delegatedArgv[2] != "--help" {
		t.Fatalf("delegated argv: %v", delegatedArgv)
	}
}

// TestDeclaredArgumentsHaveCatalogueEntries guards the single source of help texts: every option
// and positional declared by a native group or command must exist in the embedded catalogue, so
// the rendered help says at least as much as the Python parser. A missing entry means the Go
// declaration drifted from assistant/cli.py.
func TestDeclaredArgumentsHaveCatalogueEntries(t *testing.T) {
	groups := map[string]groupDecl{
		"agenda": agendaGroupDecl(), "auto": autoGroupDecl(), "phase": phaseGroupDecl(),
		"preflight": preflightGroupDecl(), "proposal": proposalGroupDecl(), "register": registerGroupDecl(),
		"delivery": deliveryGroupDecl(), "report": reportGroupDecl(), "approval": approvalGroupDecl(),
		"mode": modeGroupDecl(), "mandate": mandateGroupDecl(), "topic": topicGroupDecl(),
		"case": caseGroupDecl(), "person": personGroupDecl(), "message": messageGroupDecl(),
		"context": contextGroupDecl(), "channel": channelGroupDecl(), "mail": mailGroupDecl(),
		"note": noteGroupDecl(), "log": logGroupDecl(), "link": linkGroupDecl(),
		"routing": routingGroupDecl(), "repo": repoGroupDecl(), "rule": ruleGroupDecl(),
		"follow": followGroupDecl(), "style": styleGroupDecl(), "learning": learningGroupDecl(),
		"checkpoint": checkpointGroupDecl(), "setting": settingGroupDecl(),
		"wakeup": wakeupGroupForHelp(), "wakeup pace": paceGroupForHelp(),
	}
	for object, g := range groups {
		for _, verb := range g.order {
			decl := g.verbs[verb]
			if !declHasMetadata(decl.decl) {
				continue
			}
			requireCatalogueArguments(t, object+" "+verb, decl.decl, decl.internal)
		}
	}
	for public, decl := range map[string]commandDecl{
		"state": stateHelpDecl(), "brief": briefHelpDecl(), "to-handle": toHandleHelpDecl(),
		"welcome": welcomeHelpDecl(), "demo": demoHelpDecl(), "wakeup list": wakeupListHelpDecl(),
	} {
		requireCatalogueArguments(t, public, decl, "")
	}
}

// requireCatalogueArguments checks one command path against the catalogue: the entry exists and
// covers every declared option flag and positional name.
func requireCatalogueArguments(t *testing.T, public string, decl commandDecl, internal string) {
	t.Helper()
	entry, ok := catalogueEntryFor(public)
	if !ok {
		t.Errorf("%s: no catalogue entry", public)
		return
	}
	if entry.Kind != "leaf" {
		// A group entry (wakeup pace inside the wakeup group) is covered by its own group decl.
		return
	}
	for _, opt := range decl.options {
		found := false
		for _, cat := range entry.Options {
			if len(cat.Flags) > 0 && cat.Flags[0] == opt.flag {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s: option %s missing from the catalogue", public, opt.flag)
		}
	}
	for _, pos := range decl.positionals {
		found := false
		for _, cat := range entry.Positionals {
			// A positional's public name is its metavar, the English translation of its
			// internal name when argparse has one.
			if cat.Name == pos.name || cat.Dest == pos.name ||
				englishNames().OptionName(cat.Dest, internal) == pos.name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s: positional %s missing from the catalogue", public, pos.name)
		}
	}
}
