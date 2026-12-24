// The generator owns the page; this test only compares it with the render.

package main

import (
	"os"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const referencePage = "../../docs/reference/ERRORS.md"

func TestReferencePageIsTheRender(t *testing.T) {
	data, err := os.ReadFile(referencePage)
	if err != nil {
		t.Fatal(err)
	}
	head, ok := core.SplitReference(string(data))
	if !ok {
		t.Fatalf("%s holds no %q section", referencePage, core.ReferenceSection)
	}
	want := head + core.RenderReference(core.ErrorCatalogue(), core.ReferenceLeadingExits...)
	if string(data) != want {
		t.Errorf("%s is not the render of locales/errors.json: run `go run ./tools/errors_doc`", referencePage)
	}
}
