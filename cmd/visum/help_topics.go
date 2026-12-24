// The help pages live in the binary: the guides do not travel with it, and an agent may have no network and
// no checkout.
package main

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type helpTopic struct {
	summaryKey string
	render     func(tr *core.Translator) string
}

// A function, not a variable: the `mcp` page reads the command table, which holds the handler of `help`.
func helpTopics() map[string]helpTopic {
	return map[string]helpTopic{
		"bridge": {summaryKey: "help.topic.bridge", render: renderBridgeHelp},
		"errors": {summaryKey: "help.topic.errors", render: renderErrorsHelp},
		"json":   {summaryKey: "help.topic.json", render: renderJSONHelp},
		"mcp":    {summaryKey: "help.topic.mcp", render: renderMCPHelp},
		"role":   {summaryKey: "help.topic.role", render: renderRoleHelp},
		"wake":   {summaryKey: "help.topic.wake", render: renderWakeHelp},
		"write":  {summaryKey: "help.topic.write", render: renderWriteHelp},
	}
}

func helpTopicNames() []string {
	names := make([]string, 0, len(helpTopics()))
	for name := range helpTopics() {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Nothing is opened but the catalogue.
func runHelp(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	parsed := parseLeaf(argv[req.index+1:], before, leafSpec{})
	if parsed.help {
		return writeHelp(argv, "help", stdout, stderr)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer("help"),
			"argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer("help"), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if len(parsed.unknown) > 0 || len(parsed.positionals) > 1 {
		return writeUsage(argv, nil, unrecognizedReason(append(append([]string{}, parsed.unknown...),
			parsed.positionals...)), stdout, stderr)
	}
	tr := helpTranslator()
	tr.Prog = core.ProgramName(prog0)
	if len(parsed.positionals) == 0 {
		return outcome(exitOK, writeText(stdout, renderHelpTopics(tr)))
	}
	topic, known := helpTopics()[parsed.positionals[0]]
	if !known {
		return writeUsage(argv, stringPointer("help"), "argument topic: invalid choice: '"+parsed.positionals[0]+
			"' (choose from "+strings.Join(helpTopicNames(), ", ")+")", stdout, stderr)
	}
	return outcome(exitOK, writeText(stdout, topic.render(tr)))
}

func renderHelpTopics(tr *core.Translator) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n%s\n\n", helpFill(tr, helpRaw(tr, "help.topics.objects")), helpRaw(tr, "help.topics.title"))
	names := helpTopicNames()
	width := columnWidth(names)
	for _, name := range names {
		printArgLine(&b, name, helpRaw(tr, helpTopics()[name].summaryKey), width)
	}
	fmt.Fprintf(&b, "\n%s\n", helpFill(tr, helpRaw(tr, "help.topics.usage")))
	return b.String()
}

// No `{field}` is substituted, so a page may hold braces.
func helpRaw(tr *core.Translator, key string) string {
	if catalogue, ok := tr.Catalog(tr.Language()); ok {
		if text, found := catalogue[key]; found {
			return text
		}
	}
	if catalogue, ok := tr.Catalog(core.LangEnglish); ok {
		if text, found := catalogue[key]; found {
			return text
		}
	}
	return key
}

func helpFill(tr *core.Translator, text string) string {
	prog := tr.Prog
	if prog == "" {
		prog = "visum"
	}
	return strings.ReplaceAll(text, "{prog}", prog)
}

func helpParagraph(b *strings.Builder, tr *core.Translator, indent, text string) {
	text = helpFill(tr, text)
	cont := indent
	if strings.HasPrefix(text, "- ") {
		cont += "  "
	}
	wrapped := wrapText(text, cont, helpWidth-len(cont))
	fmt.Fprintf(b, "%s%s\n", indent, wrapped)
}

func helpCode(b *strings.Builder, indent string, lines ...string) {
	for _, line := range lines {
		if line == "" {
			b.WriteString("\n")
			continue
		}
		fmt.Fprintf(b, "%s%s\n", indent, line)
	}
}

func helpCommandDecl() commandDecl {
	return commandDecl{positionals: []posDecl{{name: "topic", help: "arg.help_topic"}}}
}
