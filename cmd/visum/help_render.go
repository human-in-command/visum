// Rendering help is strictly side-effect free.
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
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

type catalogueText struct {
	Key  string `json:"key,omitempty"`
	Text string `json:"text,omitempty"`
}

type catalogueOption struct {
	Flags         []string      `json:"flags,omitempty"`
	Help          catalogueText `json:"help,omitempty"`
	Metavar       string        `json:"metavar,omitempty"`
	Required      bool          `json:"required,omitempty"`
	OptionalValue bool          `json:"optionalValue,omitempty"`
	VariadicValue bool          `json:"variadicValue,omitempty"`
}

type cataloguePositional struct {
	Name     string        `json:"name,omitempty"`
	Help     catalogueText `json:"help,omitempty"`
	Required bool          `json:"required,omitempty"`
	Variadic bool          `json:"variadic,omitempty"`
}

type catalogueEntry struct {
	Kind        string                   `json:"kind,omitempty"`
	Description catalogueText            `json:"description,omitempty"`
	Positionals []cataloguePositional    `json:"positionals,omitempty"`
	Options     []catalogueOption        `json:"options,omitempty"`
	Verbs       map[string]catalogueText `json:"verbs,omitempty"`
}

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

func catalogueEntryFor(public string) (catalogueEntry, bool) {
	c, err := loadHelpCatalogue()
	if err != nil {
		return catalogueEntry{}, false
	}
	entry, ok := c.Commands[public]
	return entry, ok
}

// The language is read without opening the database: help stays side-effect free.
// A language that does not normalize falls back to English.
func helpTranslator() *core.Translator {
	configLang := ""
	var unmigrated *core.ConfigUnmigratedError
	if conf, err := platform.LoadConfig(); err == nil {
		configLang = conf.Opt("general", core.KeyLanguage)
	} else if errors.As(err, &unmigrated) {
		configLang = unmigrated.Language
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

func resolveHelpText(tr *core.Translator, text catalogueText) string {
	resolved := tr.TOr(text.Key, text.Text)
	if tr.Language() == core.LangEnglish {
		return tr.Anglicize(resolved)
	}
	return resolved
}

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

func optionUsage(opt catalogueOption) string {
	disp := optionDisplay(opt)
	if opt.Required {
		return disp
	}
	return "[" + disp + "]"
}

func positionalDisplay(pos cataloguePositional) string {
	name := pos.Name
	if pos.Variadic {
		name += " ..."
	}
	return name
}

func positionalUsage(pos cataloguePositional) string {
	name := positionalDisplay(pos)
	if pos.Required {
		return name
	}
	return "[" + name + "]"
}

// In columns: a longer name goes on its own line, as argparse does.
const helpColumnCap = 44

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

func printHelpOption(b *strings.Builder, width int) {
	printArgLine(b, "-h, --help", "show this help message and exit", width)
}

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
