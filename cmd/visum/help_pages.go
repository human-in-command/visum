// The prose pages of `visum help`: the agent's role (`role`) and the ways a write takes (`write`). Each page is a
// title, an introduction, sections of items and a closing paragraph, all from the locale catalogues, so the binary
// carries the essentials of the agent guide in English and in French.
package main

import (
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// helpSection is one section of a prose page: its key and the number of its items (`help.<page>.<key>.<n>`).
type helpSection struct {
	key   string
	items int
}

// roleSections are the sections of `visum help role`.
var roleSections = []helpSection{{"session", 3}, {"source", 4}, {"talking", 2}, {"replying", 4}, {"memory", 4}}

// writeSections are the sections of `visum help write`.
var writeSections = []helpSection{{"preflight", 3}, {"modes", 3}, {"channels", 3}, {"auto", 3}, {"approval", 3}}

// prosePageKeys are the locale keys of a prose page, in the order it shows them.
func prosePageKeys(page string, sections []helpSection) []string {
	keys := []string{"help." + page + ".title", "help." + page + ".intro"}
	for _, section := range sections {
		keys = append(keys, fmt.Sprintf("help.%s.%s.title", page, section.key))
		for i := 1; i <= section.items; i++ {
			keys = append(keys, fmt.Sprintf("help.%s.%s.%d", page, section.key, i))
		}
	}
	return append(keys, "help."+page+".more")
}

// renderProsePage writes a prose page: the title, the introduction, each section as a list, the closing paragraph.
func renderProsePage(tr *core.Translator, page string, sections []helpSection) string {
	var b strings.Builder
	b.WriteString(helpFill(tr, helpRaw(tr, "help."+page+".title")) + "\n\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help."+page+".intro"))
	for _, section := range sections {
		b.WriteString("\n" + helpRaw(tr, fmt.Sprintf("help.%s.%s.title", page, section.key)) + "\n\n")
		for i := 1; i <= section.items; i++ {
			helpParagraph(&b, tr, "  ", "- "+helpRaw(tr, fmt.Sprintf("help.%s.%s.%d", page, section.key, i)))
		}
	}
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help."+page+".more"))
	return b.String()
}

// renderRoleHelp is the page of the agent's role: the essentials of the agent guide.
func renderRoleHelp(tr *core.Translator) string { return renderProsePage(tr, "role", roleSections) }

// renderWriteHelp is the page of the ways a write takes: pre-flight, send modes, each kind of write, the approval.
func renderWriteHelp(tr *core.Translator) string { return renderProsePage(tr, "write", writeSections) }
