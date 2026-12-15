// Tests of the shared command-line reading: the global options after the command, the value options
// of the native commands, and the Python interpreter resolution.
package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseLeafReadsGlobalsAfterTheCommand(t *testing.T) {
	before, invalid := parseBeforeGlobals([]string{"--json", "--db", "before.db", "--as", "owner"}, 5)
	if invalid != "" || !before.json || before.db != "before.db" || before.actor != "titulaire" {
		t.Fatalf("before globals: %+v invalid %q", before, invalid)
	}
	parsed := parseLeaf([]string{"--db", "after.db", "--as=code", "--json", "name", "value"},
		before, leafSpec{allowSpace: true})
	if parsed.globals.db != "after.db" || parsed.globals.actor != "code" || !parsed.globals.json {
		t.Errorf("after globals win: %+v", parsed.globals)
	}
	if len(parsed.positionals) != 2 || parsed.positionals[0] != "name" {
		t.Errorf("positionals: %v", parsed.positionals)
	}
}

func TestParseLeafValueOptionsAreConsumed(t *testing.T) {
	parsed := parseLeaf([]string{"--dir", "somewhere", "--force"},
		globalOpts{actor: "assistant"}, leafSpec{allowDir: true, allowForce: true})
	if parsed.missingOpt != "" || parsed.dir != "somewhere" || !parsed.dirSet || !parsed.force {
		t.Errorf("demo options: %+v", parsed)
	}
	if len(parsed.positionals) != 0 {
		t.Errorf("the dir value was taken as a positional: %v", parsed.positionals)
	}
	parsed = parseLeaf([]string{"--space"}, globalOpts{actor: "assistant"},
		leafSpec{allowSpace: true})
	if parsed.missingOpt != "--space" {
		t.Errorf("missing space value: %+v", parsed)
	}
	parsed = parseLeaf([]string{"--space", "--json"}, globalOpts{actor: "assistant"},
		leafSpec{allowSpace: true})
	if parsed.missingOpt != "--space" {
		t.Errorf("an option is not a value: %+v", parsed)
	}
}

func TestFindPythonResolution(t *testing.T) {
	dir := t.TempDir()
	interpreter := filepath.Join(dir, "python-fake")
	if err := os.WriteFile(interpreter, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUM_PYTHON", interpreter)
	got, err := findPython()
	if err != nil || got != interpreter {
		t.Errorf("configured interpreter: %q %v", got, err)
	}
	t.Setenv("VISUM_PYTHON", filepath.Join(dir, "absent-python"))
	if _, err := findPython(); err == nil {
		t.Error("a configured but absent interpreter must be refused, never skipped")
	}
}
