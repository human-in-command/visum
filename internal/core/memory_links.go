// Link systems (ported from `assistant/noyau/liens.py`): documented names, the legacy rename
// deduction and exact duplicate detection — plus the object scope a link names
// (« person:3 », `services_memoire.parse_portee` / `nom_portee`). Pure: rows in, maps and ids
// out, no database, no I/O.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// FixedLinkSystems are the documented systems that are not connectors
// (`liens.SYSTEMES_FIXES`).
var FixedLinkSystems = []string{"bridge", "tracker", "forge", "web", "fichier"}

// IntegratedConnectors are the connectors the registry delivers (`registre.INTEGRES`), sorted:
// the systems a link may name beyond the fixed ones (`services_memoire.systemes_lien`).
var IntegratedConnectors = []string{"demo", "gmail", "gmessages", "imap", "m365", "sms_gateway", "whatsapp"}

// DefaultLinkTypes is the link type of a fixed system when none is given
// (`liens.TYPE_DEFAUT`).
var DefaultLinkTypes = map[string]string{
	"bridge": "fil", "tracker": "ticket", "forge": "depot", "web": "url", "fichier": "chemin",
}

// SystemLinkTypes are the link types that belong unambiguously to the control bridge or the
// issue tracker (`liens.TYPES_SYSTEME`).
var SystemLinkTypes = map[string]string{
	"fil": "bridge", "msg": "bridge", "question": "bridge", "compte_rendu": "bridge", "ticket": "tracker",
}

// LinkRow is one `lien` row as the rename deduction reads it.
type LinkRow struct {
	ID          int64
	ObjectTable string
	ObjectID    int64
	System      string
	Type        string
	Value       string
	Label       string
}

// KnownLinkSystems answers the systems a link may name: the known connectors first, then the
// fixed systems (`services_memoire.systemes_lien`).
func KnownLinkSystems(connectorNames []string) []string {
	out := append([]string{}, connectorNames...)
	return append(out, FixedLinkSystems...)
}

// IsKnownLinkSystem says whether system is documented (a known connector or a fixed system).
func IsKnownLinkSystem(system string, knownSystems []string) bool {
	return containsString(knownSystems, system)
}

// LinkTypeDefault is the type to store for a link (`services_memoire.cle_lien`): the given
// type, else the fixed default of its system, else « message » for a connector system and
// « ref » for anything else.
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

// LinkRenames deduces {legacy system: target system} from the link types of unknown systems
// (`liens.renommages`). An unknown system is mapped only when its rows vote unambiguously for
// one target; zero votes or a tie leaves it untouched.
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

// LinkMigrationPlan answers the rename map and the duplicate ids to drop
// (`liens.plan_migration`): rows grouped by (object, target system, type, value); in a group
// touched by a rename with several rows, the keeper is the row already on the target system,
// else one with a non-empty label, else the lowest id. Pure and idempotent.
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

// ScopeTables are the tables a scope may name, stored values (`services_memoire.TABLES_PORTEE`).
var ScopeTables = []string{"personne", "dossier", "sujet", "message", "canal", "piece"}

// scopeEnglishNames maps a stored table to its public (English) scope word.
var scopeEnglishNames = map[string]string{
	"personne": "person", "dossier": "case", "sujet": "topic",
	"message": "message", "canal": "channel", "piece": "attachment",
}

var scopePattern = regexp.MustCompile(`^\s*([a-z_]+)\s*[:#/]\s*([0-9]+)\s*$`)

// ParseScopeRef reads « person:3 » (or the stored table word) into its stored table and id
// (`services_memoire.parse_portee`). Both vocabularies are accepted; anything else is refused.
func ParseScopeRef(text string) (string, int64, error) {
	m := scopePattern.FindStringSubmatch(text)
	if m == nil {
		return "", 0, fmt.Errorf("unreadable scope %q (expected table:id)", text)
	}
	word := m[1]
	table := word
	// stored vocabulary first, then the public one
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

// ScopeRef renders a stored table and id as the public scope word
// (« person:3 », `services_memoire.nom_portee`). An unknown table keeps its stored spelling.
func ScopeRef(table string, id int64) string {
	if english, ok := scopeEnglishNames[table]; ok {
		return fmt.Sprintf("%s:%d", english, id)
	}
	return fmt.Sprintf("%s:%d", table, id)
}
