package main

import (
	"bytes"
	"os"
	"testing"

	"github.com/human-in-command/visum"
)

// regenerateHelp is the command that rewrites help_texts.json from the command table.
const regenerateHelp = "VISUM_UPDATE_HELP=1 go test ./cmd/visum -run HelpTextsAreTheRender"

func TestHelpTextsAreTheRender(t *testing.T) {
	want, err := renderHelpTexts()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("VISUM_UPDATE_HELP") != "" {
		if err := os.WriteFile("help_texts.json", want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile("help_texts.json")
	if err != nil {
		t.Fatal(err)
	}
	if got = bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")); !bytes.Equal(got, want) {
		t.Errorf("help_texts.json is not the render of the command table; regenerate it:\n  %s", regenerateHelp)
	}
}

// TestEveryDescriptorArgumentHasHelpKey reads the declarations, not the file: an option or positional without a help
// key, or with a key a locale lacks, fails here before the file is even regenerated.
func TestEveryDescriptorArgumentHasHelpKey(t *testing.T) {
	locales := map[string]map[string]string{"en": localeKeys(t, visum.EnJSON), "fr": localeKeys(t, visum.FrJSON)}
	for _, d := range commandTable() {
		requireHelpKey(t, d.path, "(description)", leafDescription(d), locales)
		decl := d.declaration()
		for _, o := range decl.options {
			requireHelpKey(t, d.path, o.flag, catalogueText{Key: o.help}, locales)
		}
		for _, p := range decl.positionals {
			requireHelpKey(t, d.path, p.name, catalogueText{Key: p.help}, locales)
		}
	}
	for path, text := range commandGroups() {
		if text.Text == "" {
			requireHelpKey(t, path, "(group)", text, locales)
		}
	}
}

func TestAGroupWithoutDescriptionDoesNotRender(t *testing.T) {
	if _, err := renderedCatalogue([]commandDescriptor{{path: "orphan leaf"}}, nil); err == nil {
		t.Error("a group without a description must not render")
	}
}
