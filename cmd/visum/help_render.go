// Package main help renderer: declarative native --help / -h for the Visum CLI.
//
// All help texts live in the embedded catalogue cmd/visum/help_texts.json, which is
// produced by tools/help_catalogue.py from the argparse parser of assistant/cli.py.
// The catalogue is the single source of texts: this file only formats them. The Go
// declarations (optDecl, posDecl, commandDecl, verbDecl) keep the parsing structure
// (flags, choices, required…); the descriptions, metavars and option/positional help
// are read from the catalogue keyed by the public command path ("rule add", "state", …).
// A command or verb whose declaration carries no native answer still delegates its
// --help to Python (dispatch_read.go / write_settings.go / wakeup.go).
package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

//go:embed help_texts.json
var helpTextsEmbed []byte

const helpWidth = 100

// catalogueOption is one option of a leaf command, exactly as the Python parser exposes it.
type catalogueOption struct {
	Flags         []string `json:"flags"`
	Dest          string   `json:"dest"`
	Help          string   `json:"help"`
	Metavar       string   `json:"metavar"`
	Required      bool     `json:"required"`
	Flag          bool     `json:"flag"`
	Repeatable    bool     `json:"repeatable"`
	OptionalValue bool     `json:"optionalValue"`
	VariadicValue bool     `json:"variadicValue"`
	Choices       []string `json:"choices"`
}

// cataloguePositional is one positional of a leaf command.
type cataloguePositional struct {
	Name     string   `json:"name"`
	Dest     string   `json:"dest"`
	Metavar  string   `json:"metavar"`
	Help     string   `json:"help"`
	Required bool     `json:"required"`
	Variadic bool     `json:"variadic"`
	Choices  []string `json:"choices"`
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

// catalogueEntryFor returns the catalogue entry for one public command path ("rule add", "state", …).
func catalogueEntryFor(public string) (catalogueEntry, bool) {
	c, err := loadHelpCatalogue()
	if err != nil {
		return catalogueEntry{}, false
	}
	entry, ok := c.Commands[public]
	return entry, ok
}

// optionDisplay renders the flags + metavar part of one option, as shown in the options section.
func optionDisplay(opt catalogueOption) string {
	flags := strings.Join(opt.Flags, ", ")
	if opt.Flag || opt.Metavar == "" {
		return flags
	}
	metavar := opt.Metavar
	switch {
	case opt.OptionalValue:
		return flags + " [" + metavar + "]"
	case opt.VariadicValue:
		return flags + " " + metavar + " ..."
	default:
		return flags + " " + metavar
	}
}

// optionUsage renders one option as it appears in the usage line.
func optionUsage(opt catalogueOption) string {
	flags := strings.Join(opt.Flags, ", ")
	if opt.Flag || opt.Metavar == "" {
		if opt.Required {
			return flags
		}
		return "[" + flags + "]"
	}
	metavar := opt.Metavar
	switch {
	case opt.OptionalValue:
		inner := flags + " [" + metavar + "]"
		if opt.Required {
			return inner
		}
		return "[" + inner + "]"
	case opt.VariadicValue:
		token := flags + " " + metavar + " ..."
		if opt.Required {
			return token
		}
		return "[" + token + "]"
	default:
		token := flags + " " + metavar
		if opt.Required {
			return token
		}
		return "[" + token + "]"
	}
}

// positionalDisplay renders one positional as shown in the positional arguments section.
func positionalDisplay(pos cataloguePositional) string {
	name := pos.Name
	if pos.Metavar != "" {
		name = pos.Metavar
	}
	if len(pos.Choices) > 0 {
		name += " {" + strings.Join(choiceWords(pos.Choices), ",") + "}"
	}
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

// printEntry prints one option line in the options section, aligned on a column.
func printEntry(b *strings.Builder, opt catalogueOption, width int) {
	name := optionDisplay(opt)
	if opt.Help != "" && len(name) < width-2 {
		fmt.Fprintf(b, "  %-*s %s\n", width, name, opt.Help)
		return
	}
	fmt.Fprintf(b, "  %s\n", name)
	if opt.Help != "" {
		wrapTextInto(b, opt.Help, width+3)
	}
}

// printPositionals prints the positional arguments section.
func printPositionals(b *strings.Builder, positionals []cataloguePositional) {
	width := 24
	for _, pos := range positionals {
		name := positionalDisplay(pos)
		if len(name) > width {
			width = len(name)
		}
	}
	for _, pos := range positionals {
		name := positionalDisplay(pos)
		if pos.Help != "" && len(name) < width-2 {
			fmt.Fprintf(b, "  %-*s %s\n", width, name, pos.Help)
			continue
		}
		fmt.Fprintf(b, "  %s\n", name)
		if pos.Help != "" {
			wrapTextInto(b, pos.Help, width+3)
		}
	}
}

// usageLine builds the usage line of one leaf command from its declaration and the catalogue.
func usageLine(prog0 string, public string, decl commandDecl, entry catalogueEntry) string {
	parts := []string{prog0, public, "[-h]"}
	optByFlag := map[string]catalogueOption{}
	for _, opt := range entry.Options {
		if len(opt.Flags) > 0 {
			optByFlag[opt.Flags[0]] = opt
		}
	}
	posByName := map[string]cataloguePositional{}
	for _, pos := range entry.Positionals {
		posByName[pos.Name] = pos
	}
	// Required options first, then optional options, then positionals (Python order).
	for _, opt := range decl.options {
		catOpt, ok := optByFlag[opt.flag]
		if !ok {
			parts = append(parts, declOptionUsage(opt))
			continue
		}
		if catOpt.Required {
			parts = append(parts, optionUsage(catOpt))
		}
	}
	for _, opt := range decl.options {
		catOpt, ok := optByFlag[opt.flag]
		if !ok {
			continue
		}
		if !catOpt.Required {
			parts = append(parts, optionUsage(catOpt))
		}
	}
	for _, pos := range decl.positionals {
		catPos, ok := posByName[pos.name]
		if !ok {
			parts = append(parts, declPositionalUsage(pos))
			continue
		}
		parts = append(parts, positionalUsage(catPos))
	}
	return strings.Join(parts, " ")
}

func declOptionUsage(opt optDecl) string {
	metavar := strings.ToUpper(strings.TrimPrefix(opt.flag, "--"))
	if opt.required {
		return opt.flag + " " + metavar
	}
	return "[" + opt.flag + " " + metavar + "]"
}

func declPositionalUsage(pos posDecl) string {
	name := pos.name
	if pos.required {
		return name
	}
	return "[" + name + "]"
}

// writeCommandHelp renders one native bare command (state, brief, to-handle, welcome, demo, search…).
func writeCommandHelp(prog0, public string, decl commandDecl, stdout io.Writer) int {
	entry, ok := catalogueEntryFor(public)
	if !ok || entry.Kind != "leaf" {
		return writeCommandHelpFallback(prog0, public, decl, stdout)
	}
	return writeLeafHelp(prog0, public, decl, entry, stdout)
}

// writeVerbHelp renders one native leaf verb (rule add, wakeup show, …).
func writeVerbHelp(prog0, public string, decl verbDecl, stdout io.Writer) int {
	entry, ok := catalogueEntryFor(public)
	if !ok || entry.Kind != "leaf" {
		return writeCommandHelpFallback(prog0, public, decl.decl, stdout)
	}
	return writeLeafHelp(prog0, public, decl.decl, entry, stdout)
}

func writeLeafHelp(prog0, public string, decl commandDecl, entry catalogueEntry, stdout io.Writer) int {
	var b strings.Builder
	fmt.Fprintf(&b, "usage: %s\n\n", usageLine(prog0, public, decl, entry))
	if entry.Description != "" {
		b.WriteString(wrapText(entry.Description, "", helpWidth) + "\n\n")
	}
	if len(entry.Positionals) > 0 {
		fmt.Fprintln(&b, "positional arguments:")
		printPositionals(&b, entry.Positionals)
		fmt.Fprintln(&b)
	}
	fmt.Fprintln(&b, "options:")
	printEntry(&b, catalogueOption{Flags: []string{"-h", "--help"}, Help: "show this help message and exit"}, optionColumnWidth(entry.Options))
	for _, opt := range entry.Options {
		printEntry(&b, opt, optionColumnWidth(entry.Options))
	}
	_, err := io.WriteString(stdout, b.String())
	return outcome(exitOK, err)
}

func optionColumnWidth(options []catalogueOption) int {
	width := 24
	for _, opt := range options {
		name := optionDisplay(opt)
		if len(name) > width {
			width = len(name)
		}
	}
	return width
}

// writeCommandHelpFallback renders a help text when the catalogue has no entry: only the usage,
// built from the declaration, plus -h/--help.
func writeCommandHelpFallback(prog0, public string, decl commandDecl, stdout io.Writer) int {
	var b strings.Builder
	fmt.Fprintf(&b, "usage: %s %s [-h]\n\n", prog0, public)
	fmt.Fprintln(&b, "options:")
	printEntry(&b, catalogueOption{Flags: []string{"-h", "--help"}, Help: "show this help message and exit"}, 24)
	_, err := io.WriteString(stdout, b.String())
	return outcome(exitOK, err)
}

// writeGroupHelp renders one native group (rule, wakeup, setting, person, …): one phrase per verb.
func writeGroupHelp(prog0, object string, g groupDecl, stdout io.Writer) int {
	entry, ok := catalogueEntryFor(object)
	if !ok || entry.Kind != "group" {
		return writeGroupHelpFallback(prog0, object, g, stdout)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "usage: %s %s [-h] <verb> ...\n\n", prog0, object)
	if entry.Description != "" {
		b.WriteString(wrapText(entry.Description, "", helpWidth) + "\n\n")
	}
	fmt.Fprintln(&b, "positional arguments:")
	fmt.Fprintln(&b, "  <verb>")
	width := 12
	for _, verb := range g.order {
		if len(verb) > width {
			width = len(verb)
		}
	}
	for _, verb := range g.order {
		fmt.Fprintf(&b, "  %-*s %s\n", width, verb, entry.Verbs[verb])
	}
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "options:")
	printEntry(&b, catalogueOption{Flags: []string{"-h", "--help"}, Help: "show this help message and exit"}, 24)
	_, err := io.WriteString(stdout, b.String())
	return outcome(exitOK, err)
}

func writeGroupHelpFallback(prog0, object string, g groupDecl, stdout io.Writer) int {
	var b strings.Builder
	fmt.Fprintf(&b, "usage: %s %s [-h] <verb> ...\n\n", prog0, object)
	fmt.Fprintln(&b, "positional arguments:")
	fmt.Fprintln(&b, "  <verb>")
	for _, verb := range g.order {
		fmt.Fprintf(&b, "  %-12s\n", verb)
	}
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "options:")
	printEntry(&b, catalogueOption{Flags: []string{"-h", "--help"}, Help: "show this help message and exit"}, 24)
	_, err := io.WriteString(stdout, b.String())
	return outcome(exitOK, err)
}

// wrapTextInto appends text to b, wrapped at helpWidth with every line indented by indent spaces,
// so continuation lines keep the description column.
func wrapTextInto(b *strings.Builder, text string, indent int) {
	pad := strings.Repeat(" ", indent)
	b.WriteString(wrapText(text, pad, helpWidth))
	b.WriteString("\n")
}

func wrapText(text, indent string, width int) string {
	if width <= len(indent) {
		width = len(indent) + 40
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return indent
	}
	var b strings.Builder
	line := indent
	first := true
	for _, word := range words {
		candidate := word
		if !first {
			candidate = " " + word
		}
		if len(line)+len(candidate) > width && !first {
			b.WriteString(strings.TrimRight(line, " "))
			b.WriteString("\n")
			line = indent + word
			first = false
			continue
		}
		line += candidate
		first = false
	}
	b.WriteString(strings.TrimRight(line, " "))
	return b.String()
}

func choiceWords(values []string) []string {
	words := make([]string, len(values))
	for i, value := range values {
		words[i] = choiceEnglish(value)
	}
	return words
}

// --- Parsing-only declarations (help texts come from the catalogue) ---

func stateHelpDecl() commandDecl {
	return commandDecl{}
}

func briefHelpDecl() commandDecl {
	return commandDecl{
		options: []optDecl{
			{flag: "--today", dest: "aujourdhui", kind: optFlag},
			{flag: "--meeting", dest: "reunion", kind: optText},
			{flag: "--about", dest: "a_propos", kind: optText},
			{flag: "--message", dest: "message", kind: optText},
			{flag: "--person", dest: "personne", kind: optText},
			{flag: "--conversation", dest: "discussion", kind: optText},
			{flag: "--topic", dest: "sujet", kind: optText},
			{flag: "--space", dest: "espace", kind: optText},
			{flag: "--moment", dest: "moment", kind: optText},
		},
	}
}

func toHandleHelpDecl() commandDecl {
	return commandDecl{
		options: []optDecl{
			{flag: "--all", dest: "toutes", kind: optFlag},
			{flag: "--limit", dest: "limite", kind: optInt},
			{flag: "--checkpoint", dest: "point", kind: optText},
			{flag: "--why", dest: "pourquoi", kind: optText},
			{flag: "--messages", dest: "messages", kind: optFlag},
			{flag: "--awaiting-reply", dest: "attente", kind: optFlag},
			{flag: "--since", dest: "depuis", kind: optText},
		},
	}
}

func welcomeHelpDecl() commandDecl {
	return commandDecl{
		options: []optDecl{{flag: "--short", dest: "court", kind: optFlag}},
	}
}

func demoHelpDecl() commandDecl {
	return commandDecl{
		options: []optDecl{
			{flag: "--dir", dest: "dossier", kind: optText},
			{flag: "--force", dest: "forcer", kind: optFlag},
		},
	}
}

func settingGroupDecl() groupDecl {
	space := optDecl{flag: "--space", dest: "espace", kind: optText}
	verbs := map[string]verbDecl{
		"list": {
			decl: commandDecl{},
		},
		"reset": {
			decl: commandDecl{
				positionals: []posDecl{{name: "name", required: true}},
				options:     []optDecl{space},
			},
		},
		"set": {
			decl: commandDecl{
				positionals: []posDecl{
					{name: "name", required: true},
					{name: "value", required: true},
				},
				options: []optDecl{space},
			},
		},
	}
	return groupDecl{object: "setting", verbs: verbs, order: []string{"list", "reset", "set"}}
}

func wakeupListHelpDecl() commandDecl {
	return commandDecl{
		options: []optDecl{
			{flag: "--all", dest: "toutes", kind: optFlag},
			{flag: "--limit", dest: "limite", kind: optInt},
		},
	}
}

func wakeupGroupForHelp() groupDecl {
	pace := verbDecl{
		decl: commandDecl{
			positionals: []posDecl{{name: "action", required: true, choices: []string{"list", "set", "stop"}}},
		},
	}
	verbs := map[string]verbDecl{
		"show":     wakeupShowDecl(),
		"close":    wakeupCloseDecl(),
		"incoming": wakeupIncomingDecl(),
		"list":     {decl: wakeupListHelpDecl()},
		"pace":     pace,
	}
	return groupDecl{object: "wakeup", verbs: verbs, order: []string{"close", "incoming", "list", "pace", "show"}}
}

func paceGroupForHelp() groupDecl {
	verbs := map[string]verbDecl{
		"list": paceListDecl(),
		"set":  paceSetDecl(),
		"stop": paceStopDecl(),
	}
	return groupDecl{object: "wakeup pace", verbs: verbs, order: []string{"list", "set", "stop"}}
}

func paceSubDecl(verb string) (verbDecl, bool) {
	switch verb {
	case "list":
		return paceListDecl(), true
	case "set":
		return paceSetDecl(), true
	case "stop":
		return paceStopDecl(), true
	}
	return verbDecl{}, false
}
