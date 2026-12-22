package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// requireNativeHelp runs one help line and checks it: exit 0, plain usage and nothing on stderr.
func requireNativeHelp(t *testing.T, argv ...string) {
	t.Helper()
	stdout, stderr, code := call(t, argv...)
	if code != exitOK {
		t.Fatalf("%v: exit %d stdout %q stderr %q", argv, code, stdout, stderr)
	}
	if stderr != "" {
		t.Fatalf("%v: stderr %q", argv, stderr)
	}
	if !strings.HasPrefix(stdout, "usage: visum ") || !strings.Contains(stdout, "-h, --help") {
		t.Fatalf("%v: unexpected help: %q", argv, stdout)
	}
}

func TestNativeHelpExitZero(t *testing.T) {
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
		{"space", "--help"},
		{"space", "list", "--help"},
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
		{"space group", []string{"space", "--help"}, []string{"list"}},
		{"space list", []string{"space", "list", "--help"}, []string{"active spaces"}},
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
		{"space", "list", "--help"},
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

// TestWriteVerbHelpIsNative: the write verbs render their --help from the catalogue.
func TestWriteVerbHelpIsNative(t *testing.T) {
	requireNativeHelp(t, "preflight", "open", "--help")
	requireNativeHelp(t, "mandate", "set", "--help")
	requireNativeHelp(t, "preflight", "confirm", "--help")
}

// TestHelpLinesFitTheWidth renders the help of every catalogued command and checks that no line
// runs past the help width, unless a single word is too long to be broken.
func TestHelpLinesFitTheWidth(t *testing.T) {
	c, err := loadHelpCatalogue()
	if err != nil {
		t.Fatalf("catalogue: %v", err)
	}
	for public, entry := range c.Commands {
		rendered := &strings.Builder{}
		tr, _ := core.NewTranslator(core.DefaultLanguage)
		if entry.Kind == "group" {
			writeGroupHelp(public, entry, tr, rendered)
		} else {
			writeLeafHelp(public, entry, tr, rendered)
		}
		for _, line := range strings.Split(rendered.String(), "\n") {
			if len(line) <= helpWidth {
				continue
			}
			// Tolerated: a single word too long to break (a wide choices block or usage element).
			longest := 0
			for _, field := range strings.Fields(line) {
				if len(field) > longest {
					longest = len(field)
				}
			}
			if longest < 60 {
				t.Errorf("%s: help line over %d columns: %q", public, helpWidth, line)
			}
		}
	}
}

// TestFrenchHelpRendering checks that the help follows the configured language: the catalogue
// carries locale keys, the renderer translates them, here in French.
func TestFrenchHelpRendering(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("ASSISTANT_CONF", filepath.Join(dir, "absent", "visum.ini"))
	t.Setenv("VISUM_LANG", "fr")
	var out, errs bytes.Buffer
	code := run([]string{"rule", "add", "--help"}, &out, &errs) // run directly: `call` pins English
	stdout, stderr := out.String(), errs.String()
	if code != exitOK {
		t.Fatalf("exit %d stdout %q stderr %q", code, stdout, stderr)
	}
	for _, want := range []string{
		"ajoute une règle : une phrase", "quand elle compte", "positional arguments:", "options:",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("French help misses %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "add a rule") {
		t.Errorf("French help still shows the English description:\n%s", stdout)
	}
}

// TestMailToHelpDescribesRecipient proves that --to on mail and preflight open describes a
// recipient (arg.to) while agenda list --to keeps the end-date description (arg.au).
func TestMailToHelpDescribesRecipient(t *testing.T) {
	for _, argv := range [][]string{
		{"mail", "create", "--help"},
		{"mail", "forward", "--help"},
		{"mail", "reply", "--help"},
		{"preflight", "open", "--help"},
	} {
		stdout, stderr, code := call(t, argv...)
		if code != exitOK || stderr != "" {
			t.Fatalf("%v: exit %d stderr %q", argv, code, stderr)
		}
		if !strings.Contains(stdout, "primary recipient") || strings.Contains(stdout, "YYYY-MM-DD (inclusive)") {
			t.Errorf("%v: --to help must describe a recipient, got:\n%s", argv, stdout)
		}
	}
	stdout, stderr, code := call(t, "agenda", "list", "--help")
	if code != exitOK || stderr != "" {
		t.Fatalf("agenda list --help: exit %d stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "end date YYYY-MM-DD (inclusive)") {
		t.Errorf("agenda list --to must keep date description:\n%s", stdout)
	}
}
