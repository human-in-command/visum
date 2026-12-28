package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const regenerateReference = "VISUM_UPDATE_REFERENCE=1 go test ./cmd/visum -run CommandCatalog"

func catalogOfTable(t *testing.T) catalogue {
	t.Helper()
	cat, err := renderedCatalogue(commandTable(), commandGroups())
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func catalogTranslator(t *testing.T, lang string) *core.Translator {
	t.Helper()
	tr, err := core.NewTranslator(lang)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func catalogPageText(data []byte) string {
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func TestCommandCatalogPagesAreTheRender(t *testing.T) {
	cat := catalogOfTable(t)
	for _, page := range catalogPages {
		data, err := os.ReadFile(page.path)
		if err != nil {
			t.Fatal(err)
		}
		block, err := renderCatalogBlock(catalogTranslator(t, page.lang), cat, objectOverview)
		if err != nil {
			t.Fatal(err)
		}
		current := catalogPageText(data)
		want, err := spliceCatalog(current, block)
		if err != nil {
			t.Fatalf("%s: %v", page.path, err)
		}
		if os.Getenv("VISUM_UPDATE_REFERENCE") != "" {
			if err := os.WriteFile(page.path, []byte(want), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if current != want {
			t.Errorf("%s is not the render of the command table; regenerate it:\n  %s", page.path, regenerateReference)
		}
	}
}

func TestCommandCatalogRendersEveryCommand(t *testing.T) {
	block, err := renderCatalogBlock(catalogTranslator(t, core.LangEnglish), catalogOfTable(t), objectOverview)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range commandTable() {
		if !strings.Contains(block, "- `"+d.path+" ") && !strings.Contains(block, "- `"+d.path+"`") {
			t.Errorf("command %q is missing from the catalogue render", d.path)
		}
	}
}

func TestCommandCatalogFailsOnAnObjectInNoUsage(t *testing.T) {
	rows := slices.DeleteFunc(slices.Clone(objectOverview), func(r objectRow) bool { return r.word == "state" })
	if _, err := renderCatalogBlock(catalogTranslator(t, core.LangEnglish), catalogOfTable(t), rows); err == nil {
		t.Error("a command whose object is in no usage must not render")
	}
}

func TestCommandCatalogSpliceKeepsTheRest(t *testing.T) {
	page := "before\n" + catalogBegin + "\nold\n" + catalogEnd + "\nafter\n"
	got, err := spliceCatalog(page, catalogBegin+"\nnew\n"+catalogEnd)
	if err != nil {
		t.Fatal(err)
	}
	if want := "before\n" + catalogBegin + "\nnew\n" + catalogEnd + "\nafter\n"; got != want {
		t.Errorf("splice = %q, want %q", got, want)
	}
}

func TestCommandCatalogCRLFCheckout(t *testing.T) {
	block := catalogBegin + "\ncommand\n" + catalogEnd
	page := "before\n" + block + "\nafter\n"
	checkout := strings.ReplaceAll(page, "\n", "\r\n")
	current := catalogPageText([]byte(checkout))
	want, err := spliceCatalog(current, block)
	if err != nil {
		t.Fatal(err)
	}
	if current != want || want != page {
		t.Errorf("CRLF checkout normalized to %q and regenerated as %q, want %q", current, want, page)
	}
}
