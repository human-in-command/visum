// The reference page of an error catalogue (docs/reference/ERRORS.md), rendered from the catalogue so that the page
// cannot drift from locales/errors.json. The renderer is pure and takes any Catalogue: #829 renders the alert catalogue
// with it. The file it writes is produced by tools/errors_doc; the test that keeps it in step is errors_doc_test.go.

package core

import (
	"fmt"
	"strings"
)

// ReferenceSection is the heading that starts the generated part of a reference page: every page of a catalogue
// starts its generated part with the exit table, then one table per family.
const ReferenceSection = "## Exit codes\n"

// ExitRow is a row of the exit table that no family of the catalogue owns (the success `0` and the crash `1`).
type ExitRow struct {
	Exit    int
	Meaning string
}

// ReferenceLeadingExits are the rows of the exit table that no family owns: the success and the crash of the CLI.
var ReferenceLeadingExits = []ExitRow{
	{Exit: 0, Meaning: "Success."},
	{Exit: 1, Meaning: "Unexpected crash (a bug): no envelope, a panic trace on stderr. Please report it."},
}

// SplitReference splits a reference page at ReferenceSection: the hand-written head (the introduction, kept as is) and
// the generated part. ok is false when the page holds no such section.
func SplitReference(page string) (head string, ok bool) {
	head, _, ok = strings.Cut(page, ReferenceSection)
	return head, ok
}

// RenderReference renders the generated part of a reference page, from ReferenceSection on: the exit table (the
// leading rows first, then one row per family in the order of the catalogue), then one table per family, its codes in
// the order of the catalogue. An empty fix is shown as an em dash. The output is deterministic.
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
