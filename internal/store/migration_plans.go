// The pure decisions of the data migrations, ported from the Python functions they call: which legacy cursor rows
// go (schema.curseurs_supplantes), what an urgency rule becomes (suivi.depuis_urgence), which link systems are renamed
// and which duplicates dropped (liens.plan_migration), which account an identity was seen in
// (schema.comptes_des_identites), and the rules decisions and lessons become (rule.reprendre). Nothing here reads the
// database: the migrations read the rows, these functions decide, the migrations write.
//
// A value read from SQLite and written back untouched is kept as the driver gives it (any): it reaches the new row
// with its type, as it does in Python.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// valueKey is a comparable key for a value read from SQLite: two values give the same key when Python finds them
// equal as dictionary keys of the same type.
func valueKey(v any) string {
	switch x := v.(type) {
	case nil:
		return "n"
	case int64:
		return "i" + strconv.FormatInt(x, 10)
	case float64:
		return "f" + strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return "s" + x
	case []byte:
		return "b" + string(x)
	default:
		return fmt.Sprintf("%T:%v", v, v)
	}
}

// truthy is Python's truth value of a value read from SQLite.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case []byte:
		return len(x) > 0
	case bool:
		return x
	default:
		return true
	}
}

// isInt reports whether v is the integer want, as Python's `v == want` on a value read from SQLite.
func isInt(v any, want int64) bool {
	switch x := v.(type) {
	case int64:
		return x == want
	case float64:
		return x == float64(want)
	default:
		return false
	}
}

// pythonText is Python's str() of a value read from SQLite, for the types a text column can hold.
func pythonText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return fmt.Sprint(x)
	}
}

// ---------------------------------------------------------------- migration 26: legacy cursor rows

// cursorRow is one row of curseur: id, systeme, cle, compte_id.
type cursorRow struct {
	id                   int64
	system, key, account any
}

// supersededCursors returns the ids of the legacy cursor rows (compte_id 0) superseded by a row of an active account
// with the same systeme and cle, sorted. Never an account row.
func supersededCursors(rows []cursorRow, activeAccounts map[int64]bool) []int64 {
	covered := map[string]bool{}
	for _, r := range rows {
		if id, ok := r.account.(int64); ok && id != 0 && activeAccounts[id] {
			covered[valueKey(r.system)+"\x00"+valueKey(r.key)] = true
		}
	}
	var ids []int64
	for _, r := range rows {
		if isInt(r.account, 0) && covered[valueKey(r.system)+"\x00"+valueKey(r.key)] {
			ids = append(ids, r.id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// ---------------------------------------------------------------- migration 30: urgency rules -> follow rules

// urgencyRow is one row of regle_urgence, as migration 30 reads it.
type urgencyRow struct {
	id                                                     int64
	createdAt, kind, personID, pattern, effect, approvalID any
	validFrom, validTo                                     any
}

// followRule is the follow rule one urgency rule becomes.
type followRule struct {
	axis, level                  string
	target, personID, approvalID any
	validFrom, validTo           any
	urgencyID                    int64
}

// The axis and level of before, as suivi.AXE_DEPUIS_TYPE_URGENCE and suivi.NIVEAU_DEPUIS_EFFET map them.
var (
	axisFromUrgencyKind    = map[string]string{"personne": "sender", "mot": "keyword", "changement": "event_change"}
	levelFromUrgencyEffect = map[string]string{"reveil_immediat": "urgent", "point_suivant": "checkpoint",
		"ignorer": "mute"}
)

// changeFromPattern is suivi.changement_depuis_motif: "cancelled", "modified" or "any" from the pattern of an old
// change rule. Only whether the folded pattern holds "annul" or "modif" decides it.
func changeFromPattern(pattern any) string {
	text := "*"
	if truthy(pattern) {
		text = pythonText(pattern)
	}
	folded := foldForTermMatch(text)
	cancel, modify := strings.Contains(folded, "annul"), strings.Contains(folded, "modif")
	switch {
	case cancel && !modify:
		return "cancelled"
	case modify && !cancel:
		return "modified"
	default:
		return "any"
	}
}

// followRuleFromUrgency is suivi.depuis_urgence: the axis, target and level of an urgency rule, same approval and
// validity.
func followRuleFromUrgency(r urgencyRow) (followRule, error) {
	kind, _ := r.kind.(string)
	axis, ok := axisFromUrgencyKind[kind]
	if !ok {
		return followRule{}, fmt.Errorf("urgency rule %d: unknown type %v", r.id, r.kind)
	}
	f := followRule{axis: axis, approvalID: r.approvalID, validFrom: r.validFrom, validTo: r.validTo, urgencyID: r.id}
	switch axis {
	case "keyword":
		f.target = r.pattern
	case "event_change":
		f.target = changeFromPattern(r.pattern)
	case "sender":
		f.personID = r.personID
	}
	effect := "reveil_immediat"
	if truthy(r.effect) {
		effect = pythonText(r.effect)
	}
	if f.level, ok = levelFromUrgencyEffect[effect]; !ok {
		f.level = "urgent"
	}
	if !truthy(r.validFrom) {
		f.validFrom = r.createdAt
	}
	return f, nil
}

// ---------------------------------------------------------------- migration 31: link systems

// linkRow is one row of lien: id, objet_table, objet_id, systeme, type, valeur, libelle.
type linkRow struct {
	id                        int64
	objectTable, system, kind string
	value                     string
	objectID                  any
	label                     *string
}

// fixedLinkSystems are liens.SYSTEMES_FIXES: documented system names, never renamed.
var fixedLinkSystems = []string{"bridge", "tracker", "forge", "web", "fichier"}

// linkTypeSystem is liens.TYPES_SYSTEME: link types that belong to the control bridge or the issue tracker.
var linkTypeSystem = map[string]string{"fil": "bridge", "msg": "bridge", "question": "bridge",
	"compte_rendu": "bridge", "ticket": "tracker"}

// linkRenames is liens.renommages: {legacy system: target} for an unknown system whose rows vote for one target
// without a tie.
func linkRenames(rows []linkRow, known map[string]bool) map[string]string {
	votes := map[string]map[string]int{}
	for _, r := range rows {
		if known[r.system] {
			continue
		}
		if target, ok := linkTypeSystem[r.kind]; ok {
			if votes[r.system] == nil {
				votes[r.system] = map[string]int{}
			}
			votes[r.system][target]++
		}
	}
	out := map[string]string{}
	for system, counts := range votes {
		best, winners := 0, []string(nil)
		for target, n := range counts {
			switch {
			case n > best:
				best, winners = n, []string{target}
			case n == best:
				winners = append(winners, target)
			}
		}
		if len(winners) == 1 {
			out[system] = winners[0]
		}
	}
	return out
}

// linkMigrationPlan is liens.plan_migration: the renames, and the ids of the exact duplicates a rename makes, sorted.
// In a group touched by a rename, the row already on the target system stays, else one with a label, else the lowest
// id.
func linkMigrationPlan(rows []linkRow, known map[string]bool) (map[string]string, []int64) {
	renames := linkRenames(rows, known)
	if len(renames) == 0 {
		return renames, nil
	}
	groups := map[string][]linkRow{}
	var order []string
	for _, r := range rows {
		target := r.system
		if to, ok := renames[r.system]; ok {
			target = to
		}
		key := strings.Join([]string{r.objectTable, valueKey(r.objectID), target, r.kind, r.value}, "\x00")
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], r)
	}
	var duplicates []int64
	for _, key := range order {
		group := groups[key]
		target := strings.Split(key, "\x00")[2]
		touched := false
		for _, r := range group {
			if _, ok := renames[r.system]; ok {
				touched = true
			}
		}
		if len(group) <= 1 || !touched {
			continue
		}
		sorted := append([]linkRow(nil), group...)
		sort.SliceStable(sorted, func(i, j int) bool { return linkKeeps(sorted[i], sorted[j], target) })
		for _, r := range sorted[1:] {
			duplicates = append(duplicates, r.id)
		}
	}
	sort.Slice(duplicates, func(i, j int) bool { return duplicates[i] < duplicates[j] })
	return renames, duplicates
}

// linkKeeps orders the rows of a duplicate group, the one kept first: on the target system, then labelled, then the
// lowest id.
func linkKeeps(a, b linkRow, target string) bool {
	aOff, bOff := a.system != target, b.system != target
	if aOff != bOff {
		return !aOff
	}
	aBare, bBare := a.label == nil || strings.TrimFunc(*a.label, pythonSpace) == "",
		b.label == nil || strings.TrimFunc(*b.label, pythonSpace) == ""
	if aBare != bBare {
		return !aBare
	}
	return a.id < b.id
}

// ---------------------------------------------------------------- migration 33: the tracker-project column

// projectColumnToRename is schema.colonne_projet_a_renommer: the first projet_* column of sujet when projet_tracker
// is absent, else "".
func projectColumnToRename(columns []string) string {
	for _, c := range columns {
		if c == "projet_tracker" {
			return ""
		}
	}
	for _, c := range columns {
		if strings.HasPrefix(c, "projet_") {
			return c
		}
	}
	return ""
}
