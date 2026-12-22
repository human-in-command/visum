// The `visum help wake` page (issue #840): how to have a headless agent woken by Visum, from the binary alone. The
// prose is in the locale catalogues; the configuration block and the command lines are constants a pure test reads
// through the wake command's own parser.
package main

import (
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// wakeConfigExample is a complete detached wake configuration.
const wakeConfigExample = `[notification]
mode = command
commande_reveil = my-agent -p
detach = 1`

// wakeCommandLines are ready lines for the usual shapes of a headless agent CLI: a flag, or a sub-command, after
// which the program takes the prompt as its last argument.
var wakeCommandLines = []string{
	`commande_reveil = my-agent -p`,
	`commande_reveil = my-agent exec`,
	`commande_reveil = my-agent run --message`,
	`commande_reveil = "/opt/my agent/bin/my-agent" -p`,
}

// wakeFirstCalls are what a woken agent runs first.
var wakeFirstCalls = []string{"visum welcome --short", "visum wakeup show N --json"}

// renderWakeHelp is the page of the wake command.
func renderWakeHelp(tr *core.Translator) string {
	var b strings.Builder
	b.WriteString(helpFill(tr, helpRaw(tr, "help.wake.title")) + "\n\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.wake.intro"))
	b.WriteString("\n" + helpRaw(tr, "help.wake.config_title") + "\n\n")
	helpCode(&b, "  ", strings.Split(wakeConfigExample, "\n")...)
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.wake.lines"))
	b.WriteString("\n")
	helpCode(&b, "  ", wakeCommandLines...)
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.wake.detach"))
	helpParagraph(&b, tr, "", helpRaw(tr, "help.wake.one_at_a_time"))
	helpParagraph(&b, tr, "", helpRaw(tr, "help.wake.waiting"))
	helpParagraph(&b, tr, "", helpRaw(tr, "help.wake.try"))
	helpCode(&b, "  ", "visum wakeup test --dry-run", "visum wakeup test")
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.wake.test_exit"))
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.wake.agent"))
	helpCode(&b, "  ", wakeFirstCalls...)
	return b.String()
}
