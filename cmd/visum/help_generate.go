// The help catalogue, cmd/visum/help_texts.json, is rendered from the command table (#836): paths, verbs, options,
// positionals and help keys all come from the descriptors, the texts stay in locales/. A pure test renders it again
// and fails when the committed file differs; the same test rewrites it when VISUM_UPDATE_HELP=1.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// helpCatalogueVersion is the version of the catalogue's shape.
const helpCatalogueVersion = 2

// commandGroups is the description of every object and sub-object that only holds verbs. A new group is one entry.
func commandGroups() map[string]catalogueText {
	keys := map[string]string{
		"agenda": "grp.agenda", "agenda block": "grp.agenda bloc", "approval": "grp.parole", "attachment": "grp.piece",
		"auto": "grp.auto", "case": "grp.dossier", "channel": "grp.canal", "checkpoint": "grp.point",
		"client-key": "grp.cle-client", "collection": "grp.collecte", "context": "grp.contexte", "delivery": "grp.envoi",
		"follow": "grp.suivi", "group": "grp.groupe", "learning": "grp.apprentissage", "log": "grp.journal",
		"mail": "grp.mail", "mandate": "grp.mandat", "message": "grp.message", "mode": "grp.mode",
		"person": "grp.personne", "phase": "grp.phase", "preflight": "grp.preflight", "proposal": "grp.proposition",
		"reading": "grp.lecture", "register": "grp.registre", "repo": "grp.depot", "report": "grp.compte-rendu",
		"routing": "grp.routage", "rule": "grp.rule", "setting": "grp.reglage", "space": "grp.espace",
		"style": "grp.style", "topic": "grp.sujet", "wakeup": "grp.reveil", "wakeup pace": "grp.reveil rythme",
	}
	groups := map[string]catalogueText{
		// Two groups have a literal text and no key.
		"link": {Text: "links between records: search"},
		"note": {Text: "free notes attached to records"},
	}
	for path, key := range keys {
		groups[path] = catalogueText{Key: key}
	}
	return groups
}

// leafDescription is the help text of a leaf: its key follows its internal name.
func leafDescription(d commandDescriptor) catalogueText {
	return catalogueText{Key: "cmd." + d.internalName()}
}

// renderedCatalogue builds the catalogue of a command table. A path that only holds verbs and has no group entry is
// an error.
func renderedCatalogue(table []commandDescriptor, groups map[string]catalogueText) (catalogue, error) {
	out := catalogue{Version: helpCatalogueVersion, Commands: map[string]catalogueEntry{}}
	descriptions := map[string]catalogueText{}
	verbs := map[string][]string{} // group path -> its verbs
	for _, d := range table {
		descriptions[d.path] = leafDescription(d)
		out.Commands[d.path] = leafEntry(d)
		words := strings.Fields(d.path)
		for i := 1; i < len(words); i++ {
			group := strings.Join(words[:i], " ")
			if !slices.Contains(verbs[group], words[i]) {
				verbs[group] = append(verbs[group], words[i])
			}
		}
	}
	for group := range verbs {
		text, ok := groups[group]
		if !ok {
			return out, fmt.Errorf("group %q has no description in commandGroups", group)
		}
		descriptions[group] = text
	}
	for group, words := range verbs {
		entry := catalogueEntry{Kind: "group", Description: descriptions[group], Verbs: map[string]catalogueText{}}
		for _, verb := range words {
			entry.Verbs[verb] = descriptions[group+" "+verb]
		}
		out.Commands[group] = entry
	}
	return out, nil
}

// leafEntry is the catalogue entry of one leaf.
func leafEntry(d commandDescriptor) catalogueEntry {
	entry := catalogueEntry{Kind: "leaf", Description: leafDescription(d)}
	decl := d.declaration()
	for _, o := range decl.options {
		flags := []string{o.flag}
		if o.alias != "" {
			flags = append(flags, o.alias)
		}
		entry.Options = append(entry.Options, catalogueOption{
			Flags: flags, Help: catalogueText{Key: o.help}, Metavar: metavarOf(o), Required: o.required,
			OptionalValue: o.optionalValue, VariadicValue: o.kind == optVariadic,
		})
	}
	for _, p := range decl.positionals {
		name := p.public
		if name == "" {
			name = p.name
		}
		entry.Positionals = append(entry.Positionals, cataloguePositional{
			Name: name, Help: catalogueText{Key: p.help}, Required: p.required, Variadic: p.variadic,
		})
	}
	return entry
}

// metavarOf is the value the help shows for an option: its own when it declares one, else the closed list of its
// choices, else the flag name in capitals. A boolean option has none.
func metavarOf(o optDecl) string {
	switch {
	case o.metavar != "":
		return o.metavar
	case len(o.choices) > 0:
		return "{" + strings.Join(englishChoiceList(o.choices), ",") + "}"
	case o.kind == optFlag:
		return ""
	}
	return strings.ToUpper(strings.ReplaceAll(strings.TrimPrefix(o.flag, "--"), "-", "_"))
}

// renderHelpTexts is the content of help_texts.json: keys sorted, one space of indent, one final line feed.
func renderHelpTexts() ([]byte, error) {
	c, err := renderedCatalogue(commandTable(), commandGroups())
	if err != nil {
		return nil, err
	}
	typed, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var sorted any
	if err := json.Unmarshal(typed, &sorted); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", " ")
	if err := encoder.Encode(sorted); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
