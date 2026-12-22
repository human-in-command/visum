// Package main help renderer: native --help / -h for the Visum CLI, driven by one catalogue.
//
// The embedded catalogue cmd/visum/help_texts.json is rendered from the command table (help_generate.go);
// this file only formats it, for a leaf command or a verb group alike. A command missing from the
// catalogue is a usage failure. Rendering is strictly side-effect free.
package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

//go:embed help_texts.json
var helpTextsEmbed []byte

const helpWidth = 100

// catalogueText is one help text: its locale key when it has one, its literal fallback otherwise.
type catalogueText struct {
	Key  string `json:"key,omitempty"`
	Text string `json:"text,omitempty"`
}

// catalogueOption is one option of a leaf command, exactly as the Python parser exposes it.
type catalogueOption struct {
	Flags         []string      `json:"flags,omitempty"`
	Help          catalogueText `json:"help,omitempty"`
	Metavar       string        `json:"metavar,omitempty"`
	Required      bool          `json:"required,omitempty"`
	OptionalValue bool          `json:"optionalValue,omitempty"`
	VariadicValue bool          `json:"variadicValue,omitempty"`
}

// cataloguePositional is one positional of a leaf command; Name is its public name.
type cataloguePositional struct {
	Name     string        `json:"name,omitempty"`
	Help     catalogueText `json:"help,omitempty"`
	Required bool          `json:"required,omitempty"`
	Variadic bool          `json:"variadic,omitempty"`
}

// catalogueEntry is one entry of the catalogue: either a leaf command or a group.
type catalogueEntry struct {
	Kind        string                   `json:"kind,omitempty"`
	Description catalogueText            `json:"description,omitempty"`
	Positionals []cataloguePositional    `json:"positionals,omitempty"`
	Options     []catalogueOption        `json:"options,omitempty"`
	Verbs       map[string]catalogueText `json:"verbs,omitempty"`
}

// catalogue is the root of the embedded JSON catalogue.
type catalogue struct {
	Version  int                       `json:"version,omitempty"`
	Commands map[string]catalogueEntry `json:"commands,omitempty"`
}

var (
	helpCatalogue    *catalogue
	helpCatalogueErr error
)

func loadHelpCatalogue() (*catalogue, error) {
	if helpCatalogue != nil || helpCatalogueErr != nil {
		return helpCatalogue, helpCatalogueErr
	}
	var c catalogue
	if err := json.Unmarshal(helpTextsEmbed, &c); err != nil {
		helpCatalogueErr = err
		return nil, err
	}
	helpCatalogue = &c
	return helpCatalogue, nil
}

// catalogueEntryFor returns the catalogue entry of one public command path ("rule add", "state", …).
func catalogueEntryFor(public string) (catalogueEntry, bool) {
	c, err := loadHelpCatalogue()
	if err != nil {
		return catalogueEntry{}, false
	}
	entry, ok := c.Commands[public]
	return entry, ok
}

// helpTranslator answers the translator of the help texts: the language of the environment and
// of the configuration, without opening the database. A language that does not normalize falls
// back to English, like the rest of the CLI answer.
func helpTranslator() *core.Translator {
	configLang := ""
	if conf, err := platform.LoadConfig(); err == nil {
		configLang = conf.Opt("general", "langue")
	}
	lang, err := core.ResolveLanguage(os.Getenv(core.EnvVisumLang), os.Getenv(core.EnvAssistantLang), configLang)
	if err != nil {
		lang = core.DefaultLanguage
	}
	tr, err := core.NewTranslator(lang)
	if err != nil { // cannot happen: lang just normalized or defaulted
		tr, _ = core.NewTranslator(core.DefaultLanguage)
	}
	return tr
}

// resolveHelpText resolves one catalogue text in the translator's language; in English, option names
// cited in the text are anglicized, as `i18n.t_cmd` and `i18n.t_arg` do.
func resolveHelpText(tr *core.Translator, text catalogueText) string {
	resolved := tr.TOr(text.Key, text.Text)
	if tr.Language() == core.LangEnglish {
		return tr.Anglicize(resolved)
	}
	return resolved
}

// writeHelp renders the help of one public command path, leaf or group; a path absent from the
// catalogue is a usage failure.
func writeHelp(argv []string, public string, stdout, stderr io.Writer) int {
	entry, ok := catalogueEntryFor(public)
	if !ok {
		return writeUsage(argv, stringPointer(public), "no help for '"+public+"'", stdout, stderr)
	}
	tr := helpTranslator()
	if entry.Kind == "group" {
		return writeGroupHelp(public, entry, tr, stdout)
	}
	return writeLeafHelp(public, entry, tr, stdout)
}

// optionDisplay renders the flags + metavar part of one option, as shown in the options section.
// An option without a metavar takes no value.
func optionDisplay(opt catalogueOption) string {
	flags := strings.Join(opt.Flags, ", ")
	if opt.Metavar == "" {
		return flags
	}
	switch {
	case opt.OptionalValue:
		return flags + " [" + opt.Metavar + "]"
	case opt.VariadicValue:
		return flags + " " + opt.Metavar + " ..."
	default:
		return flags + " " + opt.Metavar
	}
}

// optionUsage renders one option as it appears in the usage line: the display form, bracketed
// when the option is optional.
func optionUsage(opt catalogueOption) string {
	disp := optionDisplay(opt)
	if opt.Required {
		return disp
	}
	return "[" + disp + "]"
}

// positionalDisplay renders one positional: its public name, variadic dots included.
func positionalDisplay(pos cataloguePositional) string {
	name := pos.Name
	if pos.Variadic {
		name += " ..."
	}
	return name
}

// positionalUsage renders one positional as it appears in the usage line.
func positionalUsage(pos cataloguePositional) string {
	name := positionalDisplay(pos)
	if pos.Required {
		return name
	}
	return "[" + name + "]"
}

// helpColumnCap bounds the name column: a name that does not fit in it with its two spaces goes on its own line, as
// argparse does with an action too wide for the help position.
const helpColumnCap = 44

// columnWidth answers the name column of a two-column section: the longest name plus the two
// separating spaces, between 22 and helpColumnCap.
func columnWidth(names []string) int {
	width := 22
	for _, name := range names {
		if len(name)+2 > width {
			width = len(name) + 2
		}
	}
	if width > helpColumnCap {
		width = helpColumnCap
	}
	return width
}

// printArgLine prints one line of a two-column section (options, positionals, verbs), wrapping
// the text at the help width with continuation lines kept on the description column.
func printArgLine(b *strings.Builder, name, text string, width int) {
	column := width + 2
	if text == "" {
		fmt.Fprintf(b, "  %s\n", name)
		return
	}
	rest := helpWidth - column
	if rest < 8 {
		rest = 8
	}
	lines := strings.Split(wrapText(text, "", rest), "\n")
	if len(name)+2 <= width {
		fmt.Fprintf(b, "  %-*s%s\n", width, name, lines[0])
		lines = lines[1:]
	} else {
		fmt.Fprintf(b, "  %s\n", name)
	}
	for _, line := range lines {
		fmt.Fprintf(b, "%*s%s\n", column, "", line)
	}
}

// printHelpOption prints the -h/--help line of the options section.
func printHelpOption(b *strings.Builder, width int) {
	printArgLine(b, "-h, --help", "show this help message and exit", width)
}

// writeLeafHelp renders one leaf command from its catalogue entry.
func writeLeafHelp(public string, entry catalogueEntry, tr *core.Translator, stdout io.Writer) int {
	var b strings.Builder
	usage := []string{"usage: visum", public, "[-h]"}
	for _, opt := range entry.Options {
		usage = append(usage, optionUsage(opt))
	}
	for _, pos := range entry.Positionals {
		usage = append(usage, positionalUsage(pos))
	}
	b.WriteString(wrapUsageParts(usage))
	b.WriteString("\n\n")
	if entry.Description.Key != "" || entry.Description.Text != "" {
		b.WriteString(wrapText(resolveHelpText(tr, entry.Description), "", helpWidth) + "\n\n")
	}
	if len(entry.Positionals) > 0 {
		fmt.Fprintln(&b, "positional arguments:")
		names := make([]string, len(entry.Positionals))
		for i, pos := range entry.Positionals {
			names[i] = positionalDisplay(pos)
		}
		width := columnWidth(names)
		for i, pos := range entry.Positionals {
			printArgLine(&b, names[i], resolveHelpText(tr, pos.Help), width)
		}
		fmt.Fprintln(&b)
	}
	fmt.Fprintln(&b, "options:")
	names := []string{"-h, --help"}
	for _, opt := range entry.Options {
		names = append(names, optionDisplay(opt))
	}
	width := columnWidth(names)
	printHelpOption(&b, width)
	for _, opt := range entry.Options {
		printArgLine(&b, optionDisplay(opt), resolveHelpText(tr, opt.Help), width)
	}
	_, err := io.WriteString(stdout, b.String())
	return outcome(exitOK, err)
}

// writeGroupHelp renders one verb group from its catalogue entry: one phrase per verb, sorted.
func writeGroupHelp(public string, entry catalogueEntry, tr *core.Translator, stdout io.Writer) int {
	var b strings.Builder
	fmt.Fprintf(&b, "usage: visum %s [-h] <verb> ...\n\n", public)
	if entry.Description.Key != "" || entry.Description.Text != "" {
		b.WriteString(wrapText(resolveHelpText(tr, entry.Description), "", helpWidth) + "\n\n")
	}
	fmt.Fprintln(&b, "positional arguments:")
	fmt.Fprintln(&b, "  <verb>")
	verbs := make([]string, 0, len(entry.Verbs))
	for verb := range entry.Verbs {
		verbs = append(verbs, verb)
	}
	sort.Strings(verbs)
	width := columnWidth(verbs)
	for _, verb := range verbs {
		printArgLine(&b, verb, resolveHelpText(tr, entry.Verbs[verb]), width)
	}
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "options:")
	printHelpOption(&b, columnWidth(verbs))
	_, err := io.WriteString(stdout, b.String())
	return outcome(exitOK, err)
}

// wrapUsageParts joins the usage elements and wraps at the help width, breaking between
// elements only, continuation lines aligned under the command words as argparse does.
func wrapUsageParts(parts []string) string {
	indent := strings.Repeat(" ", len("usage: "))
	var b strings.Builder
	line := parts[0]
	for _, part := range parts[1:] {
		candidate := line + " " + part
		if len(candidate) > helpWidth && line != parts[0] {
			b.WriteString(line)
			b.WriteString("\n")
			line = indent + part
			continue
		}
		line = candidate
	}
	b.WriteString(line)
	return b.String()
}

// wrapText wraps text at width; indent prefixes the continuation lines only, so they keep their
// column. A single word longer than the width stays whole.
func wrapText(text, indent string, width int) string {
	words := strings.Fields(text)
	if len(words) == 0 {
		return ""
	}
	var b strings.Builder
	line := words[0]
	for _, word := range words[1:] {
		if len(line)+1+len(word) > width {
			b.WriteString(line)
			b.WriteString("\n")
			line = indent + word
			continue
		}
		line += " " + word
	}
	b.WriteString(line)
	return b.String()
}
