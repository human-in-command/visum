package core

import (
	"os"
	"strings"
	"testing"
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
	head, ok := SplitReference(string(data))
	if !ok {
		t.Fatalf("%s holds no %q section", referencePage, ReferenceSection)
	}
	want := head + RenderReference(ErrorCatalogue(), ReferenceLeadingExits...)
	if string(data) != want {
		t.Errorf("%s is not the render of locales/errors.json: run `go run ./tools/errors_doc`", referencePage)
	}
}

// TestRenderReferenceIsDeterministic checks the render of a small catalogue: families in their order, codes in the order
// of the catalogue, an empty fix as an em dash, and the leading rows before the families. The catalogue is not the error
// catalogue: the renderer serves any catalogue of this shape.
func TestRenderReferenceIsDeterministic(t *testing.T) {
	c := Catalogue{
		Families: []Family{{Name: "usage", Exit: 2, Meaning: "Bad call."}, {Name: "conflict", Exit: 6, Meaning: "Changed."}},
		Codes: []Code{
			{Public: "zeta", Family: "conflict", Message: "Late."},
			{Public: "alpha", Family: "usage", Message: "Early.", Fix: "retry"},
		},
	}
	got := RenderReference(c, ExitRow{Exit: 0, Meaning: "Success."})
	want := ReferenceSection + "\n" +
		"| Exit | Family | Meaning |\n|---|---|---|\n" +
		"| `0` | — | Success. |\n" +
		"| `2` | `usage` | Bad call. |\n" +
		"| `6` | `conflict` | Changed. |\n" +
		"\n## Codes\n" +
		"\n### `usage` — exit 2\n\n| Code | Meaning | Fix |\n|---|---|---|\n| `alpha` | Early. | retry |\n" +
		"\n### `conflict` — exit 6\n\n| Code | Meaning | Fix |\n|---|---|---|\n| `zeta` | Late. | — |\n"
	if got != want {
		t.Errorf("render differs:\n%s", strings.TrimSpace(got))
	}
}
