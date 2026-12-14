// The pure decisions of migrations 34 and 37, ported from the Python functions they call: which account an identity
// was seen in (schema.comptes_des_identites), which lesson replaced which (versions.lecons_remplacees), and the rules
// the decisions and lessons of before become (rule.reprendre), their text kept to the letter.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"sort"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------- migration 34: the account of an identity

// identityRow is one current row of identite: id, personne_id, type, valeur.
type identityRow struct {
	id       int64
	personID any
	kind     string
	value    any
}

// sighting is one place a mail address or a chat person was seen: its key, the system and the account of the channel.
type sighting struct {
	key     string
	system  string
	account any
}

// identityOrigin is the one system and account an identity was seen in.
type identityOrigin struct {
	system  string
	account any
}

// mailKey is the key of an address seen in a message or a member list: Python's ("mail", address.strip().lower()).
func mailKey(address any) string {
	text := ""
	if truthy(address) {
		text = pythonText(address)
	}
	return "mail\x00" + pythonStripLower(text)
}

// chatPersonKey is the key of a person seen in a chat: Python's ("compte_id", person id).
func chatPersonKey(personID any) string {
	return "compte_id\x00" + valueKey(personID)
}

// accountsOfIdentities is schema.comptes_des_identites: {identity id: origin} for the identities seen in one system and
// account only. Seen in several, or in a channel whose account is unknown: left out, nothing is guessed.
func accountsOfIdentities(identities []identityRow, sightings []sighting) map[int64]identityOrigin {
	byKey := map[string]map[string]identityOrigin{}
	for _, s := range sightings {
		if byKey[s.key] == nil {
			byKey[s.key] = map[string]identityOrigin{}
		}
		byKey[s.key][s.system+"\x00"+valueKey(s.account)] = identityOrigin{system: s.system, account: s.account}
	}
	found := map[int64]identityOrigin{}
	for _, ident := range identities {
		key := ident.kind + "\x00" + valueKey(ident.personID)
		if ident.kind == "mail" {
			key = mailKey(ident.value)
		}
		origins := byKey[key]
		if len(origins) != 1 {
			continue
		}
		for _, origin := range origins {
			if origin.account != nil {
				found[ident.id] = origin
			}
		}
	}
	return found
}

// ---------------------------------------------------------------- migration 37: decisions and lessons -> rules

// decisionRow is one row of decision, as migration 37 reads it.
type decisionRow struct {
	id                                              int64
	createdAt, text, category, scopeTable, scopeID  any
	approvalID, ticket, saidAt, validTo, replacesID any
}

// lessonRow is one row of lecon, as migration 37 reads it.
type lessonRow struct {
	id                                                               int64
	createdAt, text, category, logID, approvalID, status, obsoleteAt any
}

// axisTargets is one axis of a rule and its target ids, in the order Python's dictionary keeps them.
type axisTargets struct {
	axis string
	ids  []any
}

// ruleTarget is one target of a carried rule: the axis and the id.
type ruleTarget struct {
	axis string
	id   any
}

// carriedRule is the rule one decision or lesson becomes.
type carriedRule struct {
	number                                      int64
	createdAt, text, approvalID, saidAt, ticket any
	source                                      string
	toSort                                      int64
	retiredAt                                   any
	replacedBy                                  *int64
	originTable                                 string
	originID                                    int64
	category                                    any
	targets                                     []ruleTarget
}

// ruleColumns is rule.TOUTES_COLONNES: the column of rule_target for each axis, the most precise first.
var ruleColumns = map[string]string{"discussion": "canal_id", "personne": "personne_id", "groupe": "groupe_id",
	"sujet": "sujet_id", "type_discussion": "canal_type", "compte": "compte_id", "espace": "espace_id",
	"dossier": "dossier_id", "message": "message_id"}

// ruleAxisTables is rule.TABLES: the table that holds the ids of each axis.
var ruleAxisTables = map[string]string{"discussion": "canal", "personne": "personne", "groupe": "groupe",
	"sujet": "sujet", "compte": "compte", "espace": "espace", "dossier": "dossier", "message": "message"}

const (
	sourceSaid    = "dit_titulaire"
	sourceDeduced = "deduit"
)

// historyAfter is one row of historique a lesson was retired with: ligne_id and apres.
type historyAfter struct {
	lineID, after any
}

// replacedLessons is versions.lecons_remplacees: {retired lesson id: id of the lesson that replaced it}, from the
// `apres = 'lecon:<id>'` rows of historique, the last one winning.
func replacedLessons(rows []historyAfter) map[int64]int64 {
	out := map[int64]int64{}
	for _, r := range rows {
		after := ""
		if truthy(r.after) {
			after = pythonText(r.after)
		}
		digits, ok := strings.CutPrefix(after, "lecon:")
		lineID, isID := r.lineID.(int64)
		if !ok || !isID || digits == "" || strings.Trim(digits, "0123456789") != "" {
			continue
		}
		if n, err := strconv.ParseInt(digits, 10, 64); err == nil {
			out[lineID] = n
		}
	}
	return out
}

// rawRule is one decision or lesson before it is numbered: rule.reprendre's `brutes`.
type rawRule struct {
	createdAt      any
	table          string
	id             int64
	text, category any
	approvalID     any
	saidAt, ticket any
	targets        []axisTargets
	source         string
	retired        any
}

// lessRaw orders the raw rules as Python's sort on (cree_le, table, id).
func lessRaw(a, b rawRule) bool {
	as, aok := a.createdAt.(string)
	bs, bok := b.createdAt.(string)
	if !aok || !bok {
		as, bs = valueKey(a.createdAt), valueKey(b.createdAt)
	}
	if as != bs {
		return as < bs
	}
	if a.table != b.table {
		return a.table < b.table
	}
	return a.id < b.id
}

// originKey keys a decision or lesson by its table and id.
func originKey(table string, id any) string {
	return table + "\x00" + valueKey(id)
}

// carryOverRules is rule.reprendre: the rules the decision and lesson rows become, oldest first, numbered from 1.
// replacements: {lesson id: id of the lesson replacing it}; logs: {log entry key: targets}, whose people and topic
// become the targets of a lesson; existing: {axis: id keys in the database}, a target no longer there being left out.
// A current row arrives to sort; a closed one arrives removed.
func carryOverRules(decisions []decisionRow, lessons []lessonRow, replacements map[int64]int64,
	logs map[string][]axisTargets, existing map[string]map[string]bool) []carriedRule {
	raws := make([]rawRule, 0, len(decisions)+len(lessons))
	for _, d := range decisions {
		var targets []axisTargets
		axis := d.scopeTable
		if s, ok := axis.(string); ok && s == "canal" {
			axis = "discussion"
		}
		if truthy(axis) {
			name, _ := axis.(string)
			targets = []axisTargets{{axis: name, ids: []any{d.scopeID}}}
		}
		raws = append(raws, rawRule{createdAt: d.createdAt, table: "decision", id: d.id, text: d.text,
			category: d.category, approvalID: d.approvalID, saidAt: d.saidAt, ticket: d.ticket, targets: targets,
			source: sourceSaid, retired: d.validTo})
	}
	for _, l := range lessons {
		var retired any
		if status, ok := l.status.(string); !ok || status != "active" {
			retired = l.createdAt
			if truthy(l.obsoleteAt) {
				retired = l.obsoleteAt
			}
		}
		source := sourceDeduced
		if truthy(l.approvalID) {
			source = sourceSaid
		}
		raws = append(raws, rawRule{createdAt: l.createdAt, table: "lecon", id: l.id, text: l.text,
			category: l.category, approvalID: l.approvalID, targets: logs[valueKey(l.logID)], source: source,
			retired: retired})
	}
	sort.SliceStable(raws, func(i, j int) bool { return lessRaw(raws[i], raws[j]) })

	numbers := map[string]int64{}
	for n, r := range raws {
		numbers[originKey(r.table, r.id)] = int64(n + 1)
	}
	links := map[string]string{}
	byID := append([]decisionRow(nil), decisions...)
	sort.SliceStable(byID, func(i, j int) bool { return byID[i].id < byID[j].id })
	for _, d := range byID {
		if d.replacesID != nil {
			links[originKey("decision", d.replacesID)] = originKey("decision", d.id)
		}
	}
	for old, replacement := range replacements {
		links[originKey("lecon", old)] = originKey("lecon", replacement)
	}

	out := make([]carriedRule, 0, len(raws))
	for _, r := range raws {
		c := carriedRule{number: numbers[originKey(r.table, r.id)], createdAt: r.createdAt, text: r.text,
			approvalID: r.approvalID, saidAt: r.saidAt, ticket: r.ticket, source: r.source, toSort: 1,
			originTable: r.table, originID: r.id, category: r.category, retiredAt: r.retired}
		if truthy(r.retired) {
			c.toSort = 0
			if to, ok := links[originKey(r.table, r.id)]; ok {
				if n, ok := numbers[to]; ok {
					c.replacedBy = &n
				}
			}
		}
		for _, at := range r.targets {
			if _, ok := ruleColumns[at.axis]; !ok {
				continue
			}
			seen := map[string]bool{}
			for _, id := range at.ids {
				k := valueKey(id)
				if seen[k] {
					continue
				}
				seen[k] = true
				if existing[at.axis][k] {
					c.targets = append(c.targets, ruleTarget{axis: at.axis, id: id})
				}
			}
		}
		out = append(out, c)
	}
	return out
}
