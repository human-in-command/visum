// Test of the error reference page: the committed docs/reference/ERRORS.md must be the render of locales/errors.json.
// It lives beside the generator, which owns the file; internal/core keeps the pure tests of the renderer.

package main

import (
	"os"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// referencePage is the committed reference page of the error catalogue, read from the repository.
const referencePage = "../../docs/reference/ERRORS.md"

// TestReferencePageIsTheRender fails when the committed page differs from the render of locales/errors.json: the
// message gives the command that regenerates it.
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
