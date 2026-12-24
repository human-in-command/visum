package core

import (
	"strings"
	"testing"
)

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
