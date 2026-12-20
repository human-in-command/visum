// Package main help renderer: native --help / -h for the Visum CLI, driven by one catalogue.
//
// All help texts live in the embedded catalogue cmd/visum/help_texts.json, produced by
// tools/help_catalogue.py from the argparse parser of assistant/cli.py. The catalogue is the
// single source: this file only formats it, for a leaf command or a verb group alike, and the
// Go declarations stay parsing-only. A public command missing from the catalogue keeps its
// Python hand-over (pythonDelegate). Rendering is strictly side-effect free and exits 0.
package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

//go:embed help_texts.json
var helpTextsEmbed []byte

const helpWidth = 100

// catalogueOption is one option of a leaf command, exactly as the Python parser exposes it.
type catalogueOption struct {
	Flags         []string `json:"flags"`
	Help          string   `json:"help"`
	Metavar       string   `json:"metavar"`
	Required      bool     `json:"required"`
	OptionalValue bool     `json:"optionalValue"`
	VariadicValue bool     `json:"variadicValue"`
}

// cataloguePositional is one positional of a leaf command; Name is its public name.
type cataloguePositional struct {
	Name     string `json:"name"`
	Help     string `json:"help"`
	Required bool   `json:"required"`
	Variadic bool   `json:"variadic"`
}

// catalogueEntry is one entry of the catalogue: either a leaf command or a group.
type catalogueEntry struct {
	Kind        string                `json:"kind"`
	Description string                `json:"description"`
	Positionals []cataloguePositional `json:"positionals"`
	Options     []catalogueOption     `json:"options"`
	Verbs       map[string]string     `json:"verbs"`
}

// catalogue is the root of the embedded JSON catalogue.
type catalogue struct {
	Version  int                       `json:"version"`
	Commands map[string]catalogueEntry `json:"commands"`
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

// writeHelp renders the native help of one public command path, leaf or group; a path absent
// from the catalogue keeps its Python hand-over.
func writeHelp(argv []string, public string, stdout, stderr io.Writer) int {
	entry, ok := catalogueEntryFor(public)
	if !ok {
		return pythonDelegate(argv, stdout, stderr)
	}
	if entry.Kind == "group" {
		return writeGroupHelp(public, entry, stdout)
	}
	return writeLeafHelp(public, entry, stdout)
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

// columnWidth answers the name column of a two-column section: the longest name, between 24 and
// the help column cap; a longer name goes on its own line, as argparse does.
const helpColumnCap = 40

func columnWidth(names []string) int {
	width := 24
	for _, name := range names {
		if len(name) > width && len(name) <= helpColumnCap {
			width = len(name)
		}
	}
	return width
}

// printArgLine prints one line of a two-column section (options, positionals, verbs), wrapping
// the text at the help width with continuation lines kept on the description column.
func printArgLine(b *strings.Builder, name, text string, width int) {
	column := width + 3
	if text == "" {
		fmt.Fprintf(b, "  %s\n", name)
		return
	}
	rest := helpWidth - column
	if rest < 20 {
		rest = 20
	}
	lines := strings.Split(wrapText(text, "", rest), "\n")
	if len(name) <= width-2 {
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
func writeLeafHelp(public string, entry catalogueEntry, stdout io.Writer) int {
	var b strings.Builder
	usage := []string{"usage: visum", public, "[-h]"}
	for _, opt := range entry.Options {
		usage = append(usage, optionUsage(opt))
	}
	for _, pos := range entry.Positionals {
		usage = append(usage, positionalUsage(pos))
	}
	b.WriteString(wrapUsage(strings.Join(usage, " ")))
	b.WriteString("\n\n")
	if entry.Description != "" {
		b.WriteString(wrapText(entry.Description, "", helpWidth) + "\n\n")
	}
	if len(entry.Positionals) > 0 {
		fmt.Fprintln(&b, "positional arguments:")
		names := make([]string, len(entry.Positionals))
		for i, pos := range entry.Positionals {
			names[i] = positionalDisplay(pos)
		}
		width := columnWidth(names)
		for i, pos := range entry.Positionals {
			printArgLine(&b, names[i], pos.Help, width)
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
		printArgLine(&b, optionDisplay(opt), opt.Help, width)
	}
	_, err := io.WriteString(stdout, b.String())
	return outcome(exitOK, err)
}

// writeGroupHelp renders one verb group from its catalogue entry: one phrase per verb, sorted.
func writeGroupHelp(public string, entry catalogueEntry, stdout io.Writer) int {
	var b strings.Builder
	fmt.Fprintf(&b, "usage: visum %s [-h] <verb> ...\n\n", public)
	if entry.Description != "" {
		b.WriteString(wrapText(entry.Description, "", helpWidth) + "\n\n")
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
		printArgLine(&b, verb, entry.Verbs[verb], width)
	}
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "options:")
	printHelpOption(&b, 24)
	_, err := io.WriteString(stdout, b.String())
	return outcome(exitOK, err)
}

// wrapUsage wraps the usage line at the help width, continuation lines aligned under the
// command words as argparse does.
func wrapUsage(usage string) string {
	indent := strings.Repeat(" ", len("usage: "))
	return wrapText(usage, indent, helpWidth)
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
