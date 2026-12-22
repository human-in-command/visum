// The command surface pinned by golden files (#835): every help page, the refusals of an unknown command or verb
// and the MCP tool schemas. The files were produced before the command table replaced the hand-kept
// lists, so a difference is a change of behaviour. To record an intended change:
// VISUM_UPDATE_GOLDEN=1 go test ./cmd/visum -run Golden
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// goldenCalls is every command line the help golden renders, derived from the help catalogue: every help page, then
// an unknown command, and for every group an unknown verb and a missing one.
func goldenCalls(t *testing.T) [][]string {
	t.Helper()
	cat, err := loadHelpCatalogue()
	if err != nil {
		t.Fatal(err)
	}
	calls := [][]string{{}, {"--help"}, {"nope"}, {"--nope"}, {"--json", "nope"}}
	for _, public := range slices.Sorted(maps.Keys(cat.Commands)) {
		words := strings.Fields(public)
		line := func(more ...string) []string { return append(slices.Clone(words), more...) }
		calls = append(calls, line("--help"))
		if cat.Commands[public].Kind == "group" {
			calls = append(calls, line(), line("nope"), append([]string{"--json"}, line("nope")...))
		}
	}
	return calls
}

// TestGoldenCommandSurface renders every help page and refusal and compares them with the golden.
func TestGoldenCommandSurface(t *testing.T) {
	dir := t.TempDir()
	database := filepath.Join(dir, "visum.db")
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("ASSISTANT_CONF", filepath.Join(dir, "absent", "visum.ini"))
	t.Setenv("ASSISTANT_DB", database)
	t.Setenv("VISUM_LANG", "en")
	var got strings.Builder
	for _, argv := range goldenCalls(t) {
		var stdout, stderr bytes.Buffer
		code := run(argv, &stdout, &stderr)
		fmt.Fprintf(&got, "$ visum %s\n[exit %d]\n%s%s", strings.Join(argv, " "), code, stdout.String(),
			stderr.String())
	}
	if _, err := os.Stat(database); !os.IsNotExist(err) {
		t.Fatalf("a golden call opened the database: %v", err)
	}
	requireGolden(t, "command_surface.golden", got.String())
}

// TestGoldenMCPTools compares the tools `visum mcp` lists, names, order and schemas, with the golden.
func TestGoldenMCPTools(t *testing.T) {
	cat, err := loadHelpCatalogue()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := core.NewTranslator(core.DefaultLanguage)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := compileMCPTools(cat, tr, mcpListing{all: true})
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for _, tool := range tools {
		var schema bytes.Buffer
		if err := json.Indent(&schema, tool.inputSchema, "", " "); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&got, "%s: visum %s [%s]\n%s\n", tool.spec.name, strings.Join(tool.spec.command, " "),
			tool.spec.catalogueKey, tool.description)
		for _, prop := range append(slices.Clone(tool.options), tool.positionals...) {
			fmt.Fprintf(&got, " %s flag=%q kind=%d variadic=%t optional=%t required=%t\n", prop.name, prop.flag,
				prop.kind, prop.variadic, prop.optionalValue, prop.required)
		}
		fmt.Fprintf(&got, "%s\n", schema.String())
	}
	requireGolden(t, "mcp_tools.golden", got.String())
}

// requireGolden compares got with one file of testdata, naming the first line that differs.
func requireGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if os.Getenv("VISUM_UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path) //nolint:gosec // a fixed file of testdata
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(string(data), "\r\n", "\n")
	if want == got {
		return
	}
	wantLines, gotLines := strings.Split(want, "\n"), strings.Split(got, "\n")
	command := ""
	for i := range min(len(wantLines), len(gotLines)) {
		if strings.HasPrefix(wantLines[i], "$ ") {
			command = wantLines[i]
		}
		if wantLines[i] != gotLines[i] {
			t.Fatalf("%s line %d (%s):\n want %q\n got  %q", name, i+1, command, wantLines[i], gotLines[i])
		}
	}
	t.Fatalf("%s: %d lines wanted, %d got", name, len(wantLines), len(gotLines))
}
