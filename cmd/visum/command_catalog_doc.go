package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const (
	catalogBegin = "<!-- BEGIN GENERATED: command-catalog -->"
	catalogEnd   = "<!-- END GENERATED: command-catalog -->"
)

type catalogPage struct {
	lang string
	path string
}

var catalogPages = []catalogPage{
	{lang: core.LangEnglish, path: "../../docs/reference/REFERENCE.md"},
	{lang: core.LangFrench, path: "../../docs/fr/REFERENCE.fr.md"},
}

func renderCatalogBlock(tr *core.Translator, cat catalogue, rows []objectRow) (string, error) {
	placed := map[string]bool{}
	var b strings.Builder
	b.WriteString(catalogBegin + "\n")
	for _, use := range objectUses {
		var lines []string
		for _, row := range rows {
			if row.use != use.use {
				continue
			}
			paths := catalogPathsOf(cat, row.word)
			if len(paths) == 0 {
				return "", fmt.Errorf("object %q has no command", row.word)
			}
			for _, path := range paths {
				placed[path] = true
				lines = append(lines, catalogLine(tr, cat, row, path))
			}
		}
		if len(lines) == 0 {
			continue
		}
		b.WriteString("\n#### " + catalogHeading(tr, use.heading) + "\n\n")
		b.WriteString(strings.Join(lines, "\n") + "\n")
	}
	for _, path := range slices.Sorted(maps.Keys(cat.Commands)) {
		if !placed[path] {
			return "", fmt.Errorf("command %q is in no usage of objectOverview", path)
		}
	}
	b.WriteString("\n" + catalogEnd)
	return b.String(), nil
}

func catalogPathsOf(cat catalogue, word string) []string {
	var paths []string
	for path := range cat.Commands {
		if first, _, _ := strings.Cut(path, " "); first == word {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return paths
}

func catalogLine(tr *core.Translator, cat catalogue, row objectRow, path string) string {
	entry := cat.Commands[path]
	text := entry.Description
	if entry.Kind == "group" {
		if path == row.word && row.summary != "" {
			text = catalogueText{Key: row.summary}
		}
		return "- `" + path + "` — " + resolveHelpText(tr, text)
	}
	parts := []string{path}
	for _, opt := range entry.Options {
		parts = append(parts, optionUsage(opt))
	}
	for _, pos := range entry.Positionals {
		parts = append(parts, positionalUsage(pos))
	}
	return "- `" + strings.Join(parts, " ") + "` — " + resolveHelpText(tr, text)
}

func catalogHeading(tr *core.Translator, key string) string {
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(helpRaw(tr, key)), ":"))
}

func spliceCatalog(page, block string) (string, error) {
	if strings.Count(page, catalogBegin) != 1 || strings.Count(page, catalogEnd) != 1 {
		return "", fmt.Errorf("the page must hold one %s and one %s", catalogBegin, catalogEnd)
	}
	start := strings.Index(page, catalogBegin)
	last := strings.Index(page, catalogEnd)
	if last < start {
		return "", fmt.Errorf("%s comes before %s", catalogEnd, catalogBegin)
	}
	return page[:start] + block + page[last+len(catalogEnd):], nil
}
