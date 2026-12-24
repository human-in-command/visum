// Pure, and takes any Catalogue: #829 renders the alert catalogue with it.

package core

import (
	"fmt"
	"strings"
)

const ReferenceSection = "## Exit codes\n"

type ExitRow struct {
	Exit    int
	Meaning string
}

var ReferenceLeadingExits = []ExitRow{
	{Exit: 0, Meaning: "Success."},
	{Exit: 1, Meaning: "Unexpected crash (a bug): no envelope, a panic trace on stderr. Please report it."},
}

func SplitReference(page string) (head string, ok bool) {
	head, _, ok = strings.Cut(page, ReferenceSection)
	return head, ok
}

// An empty fix is shown as an em dash.
func RenderReference(c Catalogue, leading ...ExitRow) string {
	var b strings.Builder
	b.WriteString(ReferenceSection)
	b.WriteString("\n| Exit | Family | Meaning |\n|---|---|---|\n")
	for _, r := range leading {
		fmt.Fprintf(&b, "| `%d` | — | %s |\n", r.Exit, r.Meaning)
	}
	for _, f := range c.Families {
		fmt.Fprintf(&b, "| `%d` | `%s` | %s |\n", f.Exit, f.Name, f.Meaning)
	}
	b.WriteString("\n## Codes\n")
	for _, f := range c.Families {
		fmt.Fprintf(&b, "\n### `%s` — exit %d\n\n| Code | Meaning | Fix |\n|---|---|---|\n", f.Name, f.Exit)
		for _, e := range c.Codes {
			if e.Family != f.Name {
				continue
			}
			fix := e.Fix
			if fix == "" {
				fix = "—"
			}
			fmt.Fprintf(&b, "| `%s` | %s | %s |\n", e.Public, e.Message, fix)
		}
	}
	return b.String()
}
