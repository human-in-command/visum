// Pure tests of the command table (#835): it and the help catalogue describe the same leaves, both ways, and what
// derives from it (command words, verbs, MCP tools, reach) holds. Nothing is opened.
package main

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// catalogueGaps are where the catalogue and the parser already disagreed before the table. Closing one changes
// a help page, so it is left to #836, which renders the catalogue from the table.
var catalogueGaps = map[string]bool{
	"watch --quiet":        true, // parsed, absent from the help
	"client-key revoke id": true, // required by the parser, optional in the help
	"client-key scope id":  true, // the same
	"collection fill-gaps": true, // a verb the group help does not list
}

func catalogueLeaves(t *testing.T) map[string]catalogueEntry {
	t.Helper()
	cat, err := loadHelpCatalogue()
	if err != nil {
		t.Fatal(err)
	}
	leaves := map[string]catalogueEntry{}
	for public, entry := range cat.Commands {
		if entry.Kind == "leaf" {
			leaves[public] = entry
		}
	}
	return leaves
}

func TestEveryCatalogueLeafHasOneDescriptor(t *testing.T) {
	leaves := catalogueLeaves(t)
	seen := map[string]bool{}
	for _, d := range commandTable() {
		if seen[d.path] {
			t.Errorf("%s: declared twice", d.path)
		}
		seen[d.path] = true
		if _, ok := leaves[d.path]; !ok {
			t.Errorf("%s: no leaf of that path in the help catalogue", d.path)
		}
	}
	for public := range leaves {
		if !seen[public] {
			t.Errorf("%s: no descriptor", public)
		}
	}
}

func TestDescriptorsAndCatalogueHaveTheSameArguments(t *testing.T) {
	leaves := catalogueLeaves(t)
	for _, d := range commandTable() {
		entry := leaves[d.path]
		requireSameOptions(t, d, entry)
		requireSamePositionals(t, d, entry)
	}
}

func requireSameOptions(t *testing.T, d commandDescriptor, entry catalogueEntry) {
	t.Helper()
	declared := map[string]optDecl{}
	for _, opt := range d.declaration().options {
		declared[opt.flag] = opt
	}
	for _, cat := range entry.Options {
		flag := cat.Flags[0]
		opt, ok := declared[flag]
		if !ok {
			t.Errorf("%s %s: in the catalogue, not declared", d.path, flag)
			continue
		}
		delete(declared, flag)
		if aliases := strings.Join(cat.Flags[1:], " "); aliases != opt.alias {
			t.Errorf("%s %s: alias %q declared, %q in the catalogue", d.path, flag, opt.alias, aliases)
		}
		if opt.required != cat.Required {
			t.Errorf("%s %s: required differs", d.path, flag)
		}
		if (opt.kind == optVariadic) != cat.VariadicValue {
			t.Errorf("%s %s: one value or more differs", d.path, flag)
		}
		if opt.kind == optFlag && cat.Metavar != "" {
			t.Errorf("%s %s: a flag with a metavar", d.path, flag)
		}
	}
	for flag := range declared {
		if !catalogueGaps[d.path+" "+flag] {
			t.Errorf("%s %s: declared, not in the catalogue", d.path, flag)
		}
	}
}

// requireSamePositionals matches positionals in order, by their public name or by the English reading of the internal
// name the parser cites in its errors.
func requireSamePositionals(t *testing.T, d commandDescriptor, entry catalogueEntry) {
	t.Helper()
	declared := d.declaration().positionals
	if len(declared) != len(entry.Positionals) {
		t.Errorf("%s: %d positionals declared, %d in the catalogue", d.path, len(declared), len(entry.Positionals))
		return
	}
	for i, cat := range entry.Positionals {
		pos := declared[i]
		if cat.Name != pos.name && englishNames().OptionName(pos.name, d.internalName()) != cat.Name &&
			choiceEnglish(cat.Name) != pos.name {
			t.Errorf("%s: positional %s declared, %s in the catalogue", d.path, pos.name, cat.Name)
		}
		if pos.required != cat.Required && !catalogueGaps[d.path+" "+cat.Name] {
			t.Errorf("%s %s: required differs", d.path, cat.Name)
		}
		if pos.variadic != cat.Variadic {
			t.Errorf("%s %s: variadic differs", d.path, cat.Name)
		}
	}
}

func TestEveryDescriptorIsComplete(t *testing.T) {
	leaves := catalogueLeaves(t)
	for _, d := range commandTable() {
		switch {
		case d.verb != nil:
			if d.run != nil || d.args != nil || d.name != "" {
				t.Errorf("%s: a leaf with a verb declares nothing else of its parsing", d.path)
			}
			if d.verb().native == nil {
				t.Errorf("%s: no handler", d.path)
			}
		case d.run == nil:
			t.Errorf("%s: no handler", d.path)
		}
		// The reach gate finds the leaf by its internal name: the one the catalogue's description carries.
		if want := strings.TrimPrefix(leaves[d.path].Description.Key, "cmd."); d.internalName() != want {
			t.Errorf("%s: internal name %q, the catalogue has %q", d.path, d.internalName(), want)
		}
		if d.effect == 0 {
			t.Errorf("%s: no effect", d.path)
		}
		if d.role != roleUnset {
			t.Errorf("%s: no leaf has a role before #795", d.path)
		}
	}
}

func TestCommandWordsAndVerbsDeriveFromTheTable(t *testing.T) {
	words := map[string]bool{}
	for _, d := range commandTable() {
		word, _, _ := strings.Cut(d.path, " ")
		words[word] = true
	}
	if got, want := slices.Sorted(maps.Keys(commands)), slices.Sorted(maps.Keys(words)); !slices.Equal(got, want) {
		t.Errorf("command words:\n got %v\nwant %v", got, want)
	}
	for word, handler := range commands {
		if handler == nil {
			t.Errorf("%s: no handler", word)
		}
	}
	cat, err := loadHelpCatalogue()
	if err != nil {
		t.Fatal(err)
	}
	for public, entry := range cat.Commands {
		if entry.Kind != "group" {
			continue
		}
		got := slices.DeleteFunc(verbsOf(public), func(verb string) bool { return catalogueGaps[public+" "+verb] })
		if want := slices.Sorted(maps.Keys(entry.Verbs)); !slices.Equal(got, want) {
			t.Errorf("%s: verbs %v, the catalogue lists %v", public, got, want)
		}
	}
	for word := range words {
		group := groupDeclOf(word)
		for _, verb := range group.order {
			d, leaf := commandOf(word + " " + verb)
			switch {
			case leaf && d.verb != nil && group.verbs[verb].internal != d.internalName():
				t.Errorf("%s %s: the group does not hold the leaf of the table", word, verb)
			case !leaf && len(verbsOf(word+" "+verb)) == 0:
				t.Errorf("%s %s: neither a leaf nor a sub-group", word, verb)
			}
		}
	}
}

func TestADescriptorWithoutHandlerGivesNoCommand(t *testing.T) {
	if handlers := commandsFrom([]commandDescriptor{{path: "orphan"}}); len(handlers) != 0 {
		t.Errorf("handlers: %v", slices.Collect(maps.Keys(handlers)))
	}
}

func TestEveryMCPToolHasOneLeaf(t *testing.T) {
	var marked []string
	for _, d := range commandTable() {
		if d.mcp != "" {
			marked = append(marked, d.mcp)
		}
	}
	listed := mcpToolOrder()
	slices.Sort(marked)
	slices.Sort(listed)
	if !slices.Equal(marked, listed) {
		t.Errorf("tools:\n marked %v\n listed %v", marked, listed)
	}
}

func TestReachAwareLeavesAreTheListOfLotL1(t *testing.T) {
	want := "agenda list, attachment list, attachment read, brief, context message, mail search, mail thread, " +
		"message mark, message search, message show, preflight list, preflight show, proposal list, proposal show, search, " +
		"space list, state, to-handle, wakeup list, wakeup show, welcome"
	if got := strings.Join(reachAwareLeaves(), ", "); got != want {
		t.Errorf("reach-aware leaves:\n got %s\nwant %s", got, want)
	}
	for _, leaf := range []string{"send", "person show", "setting set", "client-key create", "search index", ""} {
		if reachAwareLeaf(leaf) {
			t.Errorf("%q must be refused to a key with a reach (deny by default)", leaf)
		}
	}
}
