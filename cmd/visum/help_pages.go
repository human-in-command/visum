package main

import (
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// The number of a section counts its items (`help.<page>.<key>.<n>`).
type helpSection struct {
	key   string
	items int
}

var roleSections = []helpSection{{"session", 3}, {"source", 5}, {"talking", 2}, {"replying", 4}, {"memory", 4}}

const externalTextKey = "help.role.source.4"

var writeSections = []helpSection{{"preflight", 3}, {"modes", 3}, {"channels", 3}, {"auto", 3}, {"approval", 3}}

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

func renderRoleHelp(tr *core.Translator) string { return renderProsePage(tr, "role", roleSections) }

func renderWriteHelp(tr *core.Translator) string { return renderProsePage(tr, "write", writeSections) }
