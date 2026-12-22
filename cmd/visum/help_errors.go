// The `visum help errors` page: every error code of the catalogue the binary embeds, by family, with its exit code,
// its meaning and its fix. The page reads the catalogue itself, so it lists exactly what a failed call can answer.
package main

import (
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// renderErrorsHelp is the page of the error codes. The meanings and fixes are the catalogue's, in English, as the
// envelope gives them; the prose around them follows the language.
func renderErrorsHelp(tr *core.Translator) string {
	codes := core.ErrorCatalogue()
	var b strings.Builder
	b.WriteString(helpFill(tr, helpRaw(tr, "help.errors.title")) + "\n\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.errors.intro"))
	b.WriteString("\n" + helpRaw(tr, "help.errors.exits_title") + "\n\n")
	helpParagraph(&b, tr, "  ", "- "+helpRaw(tr, "help.errors.exit_ok"))
	for _, family := range codes.Families {
		helpParagraph(&b, tr, "  ", fmt.Sprintf("- %d %s: %s", family.Exit, family.Name, family.Meaning))
	}
	helpParagraph(&b, tr, "  ", "- "+helpRaw(tr, "help.errors.exit_crash"))
	fixLabel := helpRaw(tr, "help.errors.fix")
	for _, family := range codes.Families {
		fmt.Fprintf(&b, "\n%s (exit %d)\n\n", family.Name, family.Exit)
		for _, code := range codes.Codes {
			if code.Family != family.Name {
				continue
			}
			line := "- " + code.Public + ": " + code.Message
			if code.Fix != "" {
				line += " " + fixLabel + " " + code.Fix
			}
			helpParagraph(&b, tr, "  ", line)
		}
	}
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.errors.more"))
	return b.String()
}
