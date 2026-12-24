// Pure: rows in, maps and ids out; no database, no I/O.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var FixedLinkSystems = []string{"bridge", "tracker", "forge", "web", "fichier"}

var IntegratedConnectors = BuiltInConnectors

var DefaultLinkTypes = map[string]string{
	"bridge": "fil", "tracker": "ticket", "forge": "depot", "web": "url", "fichier": "chemin",
}

var SystemLinkTypes = map[string]string{
	"fil": "bridge", "msg": "bridge", "question": "bridge", "compte_rendu": "bridge", "ticket": "tracker",
}

type LinkRow struct {
	ID          int64
	ObjectTable string
	ObjectID    int64
	System      string
	Type        string
	Value       string
	Label       string
}

func KnownLinkSystems(connectorNames []string) []string {
	out := append([]string{}, connectorNames...)
	return append(out, FixedLinkSystems...)
}

func IsKnownLinkSystem(system string, knownSystems []string) bool {
	return containsString(knownSystems, system)
}

func LinkTypeDefault(system, linkType string, connectorNames []string) string {
	if linkType != "" {
		return linkType
	}
	if def, ok := DefaultLinkTypes[system]; ok {
		return def
	}
	if containsString(connectorNames, system) {
		return "message"
	}
	return "ref"
}

// A tie or zero votes leaves a system untouched: only an unambiguous vote renames it.
func LinkRenames(rows []LinkRow, knownSystems []string) map[string]string {
	known := map[string]bool{}
	for _, s := range knownSystems {
		known[s] = true
	}
	votes := map[string]map[string]int{}
	for _, row := range rows {
		if known[row.System] {
			continue
		}
		target, ok := SystemLinkTypes[row.Type]
		if !ok {
			continue
		}
		counts := votes[row.System]
		if counts == nil {
			counts = map[string]int{}
			votes[row.System] = counts
		}
		counts[target]++
	}
	out := map[string]string{}
	for system, counts := range votes {
		best := 0
		winners := []string{}
		for target, n := range counts {
			if n > best {
				best, winners = n, []string{target}
			} else if n == best {
				winners = append(winners, target)
			}
		}
		if len(winners) == 1 {
			out[system] = winners[0]
		}
	}
	return out
}

// Pure and idempotent.
func LinkMigrationPlan(rows []LinkRow, knownSystems []string) (map[string]string, []int64) {
	renames := LinkRenames(rows, knownSystems)
	if len(renames) == 0 {
		return map[string]string{}, []int64{}
	}
	type groupKey struct {
		table  string
		object int64
		system string
		kind   string
		value  string
	}
	groups := map[groupKey][]LinkRow{}
	for _, row := range rows {
		target := row.System
		if mapped, ok := renames[row.System]; ok {
			target = mapped
		}
		key := groupKey{row.ObjectTable, row.ObjectID, target, row.Type, row.Value}
		groups[key] = append(groups[key], row)
	}
	dupes := []int64{}
	for key, group := range groups {
		if len(group) <= 1 {
			continue
		}
		touched := false
		for _, row := range group {
			if _, ok := renames[row.System]; ok {
				touched = true
				break
			}
		}
		if !touched {
			continue
		}
		sorted := append([]LinkRow{}, group...)
		sort.Slice(sorted, func(i, j int) bool {
			leftOnTarget := sorted[i].System == key.system
			rightOnTarget := sorted[j].System == key.system
			if leftOnTarget != rightOnTarget {
				return leftOnTarget
			}
			leftLabeled := strings.TrimSpace(sorted[i].Label) != ""
			rightLabeled := strings.TrimSpace(sorted[j].Label) != ""
			if leftLabeled != rightLabeled {
				return leftLabeled
			}
			return sorted[i].ID < sorted[j].ID
		})
		for _, row := range sorted[1:] {
			dupes = append(dupes, row.ID)
		}
	}
	sort.Slice(dupes, func(i, j int) bool { return dupes[i] < dupes[j] })
	return renames, dupes
}

var ScopeTables = []string{"personne", "dossier", "sujet", "message", "canal", "piece"}

var scopeEnglishNames = map[string]string{
	"personne": "person", "dossier": "case", "sujet": "topic",
	"message": "message", "canal": "channel", "piece": "attachment",
}

var scopePattern = regexp.MustCompile(`^\s*([a-z_]+)\s*[:#/]\s*([0-9]+)\s*$`)

func ParseScopeRef(text string) (string, int64, error) {
	m := scopePattern.FindStringSubmatch(text)
	if m == nil {
		return "", 0, fmt.Errorf("unreadable scope %q (expected table:id)", text)
	}
	word := m[1]
	table := word
	if !containsString(ScopeTables, word) {
		found := ""
		for stored, english := range scopeEnglishNames {
			if english == word {
				found = stored
				break
			}
		}
		if found == "" {
			return "", 0, fmt.Errorf("unreadable scope %q (expected table:id)", text)
		}
		table = found
	}
	id, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil {
		return "", 0, fmt.Errorf("unreadable scope %q (expected table:id)", text)
	}
	return table, id, nil
}

func ScopeRef(table string, id int64) string {
	if english, ok := scopeEnglishNames[table]; ok {
		return fmt.Sprintf("%s:%d", english, id)
	}
	return fmt.Sprintf("%s:%d", table, id)
}
