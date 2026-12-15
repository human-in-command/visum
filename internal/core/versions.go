// One-line version history markers (ported from `assistant/noyau/versions.py`, visum#19): pure functions
// only — no database, no I/O, no clock. Once an entity reaches VersionThreshold versions, its newest value
// can carry a single-line marker ("v3 (n-1: ..., n-2: ...)") built either by walking `remplace_id` links
// (confiance, fait_personne, style_titulaire) or the inverted replacement links of the rules, where merging
// several rules into one counts as a single step.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// VersionThreshold is the number of versions an entity reaches before a marker is shown: below it, the
// history stays untold (SEUIL_VERSIONS).
const VersionThreshold = 3

// MaxVersionValue is the length a previous value is truncated to in a marker (MAX_VALEUR).
const MaxVersionValue = 50

// versionWalkLimit bounds a chain walk: a cycle or a huge chain stops here, never loops (limite).
const versionWalkLimit = 100

// whitespaceRun collapses every run of whitespace, the way `re.sub(r"\s+", " ")` does.
var whitespaceRun = regexp.MustCompile(`\s+`)

// VersionStep is one step of a newest-first version chain: the value of one version, or the values of the
// several rules a merge retired at once ("old A + old B"). An empty step renders as "-".
type VersionStep struct {
	Values []string
}

// NewVersionStep is a step of one value.
func NewVersionStep(value string) VersionStep { return VersionStep{Values: []string{value}} }

// VersionRow is one row of a versioned table as the chain walk reads it: the row id, the value shown in
// the marker, and the id of the row this one replaced (0: none, the oldest reachable row).
type VersionRow struct {
	ID         int64
	Value      string
	ReplacesID int64
}

// HistoryRow is one row of the history table as the retired-lesson walk reads it (`lecons_remplacees`).
type HistoryRow struct {
	LineID int64  // ligne_id: the retired lesson
	After  string // apres: "lecon:<id>" when the lesson was replaced
}

// StyleRow is one `style_titulaire` row as the compact summary reads it. The empty value of an enum is
// "inconnu": a field holding it is left out of the summary.
type StyleRow struct {
	Tutoiement string
	Registre   string
	Longueur   string
	Emojis     string
	Langue     string
	Opening    string // ouverture
	Closing    string // cloture
	Notes      string
	Status     string // statut
}

// flattenVersion collapses whitespace and trims: one value on one line.
func flattenVersion(value string) string {
	return strings.TrimSpace(whitespaceRun.ReplaceAllString(value, " "))
}

// TruncateVersion renders one step of a marker: every value flattened, joined by " + ", the whole line
// truncated to limit characters (counted as runes, never cutting one in two) with an ellipsis
// (tronquer). Empty values are dropped; a fully empty step
// renders as "-".
func TruncateVersion(step VersionStep, limit int) string {
	parts := make([]string, 0, len(step.Values))
	for _, v := range step.Values {
		if f := flattenVersion(v); f != "" {
			parts = append(parts, f)
		}
	}
	text := strings.Join(parts, " + ")
	if text == "" {
		return "-"
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	cut := limit - 1
	if cut < 1 {
		cut = 1
	}
	return strings.TrimRight(string(runes[:cut]), " ") + "…"
}

// VersionMarker builds the one-line history marker from a newest-first version chain (marqueur). The
// second answer is false when fewer than VersionThreshold versions exist: no marker then. Otherwise the
// marker names the total and the two previous values, each truncated to max_value characters.
func VersionMarker(chain []VersionStep, maxValue int) (string, bool) {
	if len(chain) < VersionThreshold {
		return "", false
	}
	return fmt.Sprintf("v%d (n-1: %s, n-2: %s)", len(chain),
		TruncateVersion(chain[1], maxValue), TruncateVersion(chain[2], maxValue)), true
}

// ReplaceChain walks `remplace_id` links from id back to the oldest reachable row and answers the
// newest-first value chain (chaine_remplace). A cycle, a missing target or a chain past the walk limit
// stops the walk; the ids already seen are never walked twice.
func ReplaceChain(currentID int64, rowsByID map[int64]VersionRow) []VersionStep {
	chain := []VersionStep{}
	seen := map[int64]bool{}
	for currentID != 0 && !seen[currentID] && len(chain) < versionWalkLimit {
		row, ok := rowsByID[currentID]
		if !ok {
			break
		}
		seen[currentID] = true
		chain = append(chain, NewVersionStep(row.Value))
		currentID = row.ReplacesID
	}
	return chain
}

// ReplacedLessons maps each retired lesson to the lesson that replaced it, from history rows whose
// `apres` is "lecon:<id>": the way lessons recorded a replacement before migration 37
// (`lecons_remplacees`). The last row of a lesson wins.
func ReplacedLessons(rows []HistoryRow) map[int64]int64 {
	replaced := map[int64]int64{}
	for _, r := range rows {
		after := r.After
		if !strings.HasPrefix(after, "lecon:") {
			continue
		}
		id, err := strconv.ParseInt(after[len("lecon:"):], 10, 64)
		if err != nil {
			continue
		}
		replaced[r.LineID] = id
	}
	return replaced
}

// Predecessors maps a replacement id to the sorted ids of what it replaced, from the
// {replaced id: replacement id} map of ReplacedLessons (`predecesseurs`).
func Predecessors(replaced map[int64]int64) map[int64][]int64 {
	preds := map[int64][]int64{}
	ids := make([]int64, 0, len(replaced))
	for oldID := range replaced {
		ids = append(ids, oldID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, oldID := range ids {
		newID := replaced[oldID]
		preds[newID] = append(preds[newID], oldID)
	}
	return preds
}

// RuleChain walks the inverted replacement links level by level, so merging several rules into one counts
// as a single step (`chaine_regle`): the current text first, then one step per level of retired rules. An
// id absent from texts ends the walk; a cycle stops it.
func RuleChain(currentID int64, textsByID map[int64]string, predsByID map[int64][]int64) []VersionStep {
	if _, ok := textsByID[currentID]; !ok {
		return []VersionStep{}
	}
	chain := []VersionStep{NewVersionStep(textsByID[currentID])}
	seen := map[int64]bool{currentID: true}
	front := []int64{currentID}
	for len(front) > 0 && len(chain) < versionWalkLimit {
		next := []int64{}
		for _, rid := range front {
			for _, pred := range predsByID[rid] {
				if !seen[pred] {
					if _, ok := textsByID[pred]; ok {
						seen[pred] = true
						next = append(next, pred)
					}
				}
			}
		}
		if len(next) == 0 {
			break
		}
		values := make([]string, 0, len(next))
		for _, id := range next {
			values = append(values, textsByID[id])
		}
		chain = append(chain, VersionStep{Values: values})
		front = next
	}
	return chain
}

// styleValueNames are the English names of the `style_titulaire` enum values (i18n values category): a
// value with no entry keeps its French name, the way `nom_en` leaves an unknown name unchanged.
var styleValueNames = map[string]string{
	"tu":        "informal_address",
	"vous":      "formal_address",
	"variable":  "variable",
	"familier":  "casual",
	"cordial":   "cordial",
	"neutre":    "neutral",
	"formel":    "formal",
	"technique": "technical",
	"courte":    "short",
	"moyenne":   "medium",
	"detaillee": "detailed",
	"jamais":    "never",
	"rare":      "rare",
	"frequent":  "frequent",
	"propose":   "proposed",
	"valide":    "valid",
	"refuse":    "refused",
}

// styleValueEnglish names a `style_titulaire` enum value in English, unchanged when unknown.
func styleValueEnglish(value string) string {
	if name, ok := styleValueNames[value]; ok {
		return name
	}
	return value
}

// StyleSummary is the compact one-line summary of a `style_titulaire` row (`resume_style`): the known
// fields in English, then the language, the opening, the closing and the notes; the status when nothing
// else is known; "-" for an empty row.
func StyleSummary(row StyleRow) string {
	parts := []string{}
	for _, field := range []struct{ value string }{
		{row.Tutoiement}, {row.Registre}, {row.Longueur},
	} {
		if field.value != "" && field.value != "inconnu" {
			parts = append(parts, styleValueEnglish(field.value))
		}
	}
	if row.Emojis != "" && row.Emojis != "inconnu" {
		parts = append(parts, "emojis="+styleValueEnglish(row.Emojis))
	}
	if v := strings.TrimSpace(row.Langue); v != "" {
		parts = append(parts, v)
	}
	if v := strings.TrimSpace(row.Opening); v != "" {
		parts = append(parts, "opening="+v)
	}
	if v := strings.TrimSpace(row.Closing); v != "" {
		parts = append(parts, "closing="+v)
	}
	if v := strings.TrimSpace(row.Notes); v != "" {
		parts = append(parts, v)
	}
	if len(parts) > 0 {
		return strings.Join(parts, ", ")
	}
	if row.Status != "" {
		return styleValueEnglish(row.Status)
	}
	return "-"
}

// StyleMarker combines the one-line markers of the contributing `style_titulaire` rows into a single
// line (`marqueur_style`): the marker alone when one row contributes, one "#<id>: <marker>" per row
// otherwise. The second answer is false when no row contributes.
func StyleMarker(markersByID []StyleMarkerLine) (string, bool) {
	if len(markersByID) == 0 {
		return "", false
	}
	if len(markersByID) == 1 {
		return markersByID[0].Marker, true
	}
	parts := make([]string, 0, len(markersByID))
	for _, m := range markersByID {
		parts = append(parts, fmt.Sprintf("#%d: %s", m.ID, m.Marker))
	}
	return strings.Join(parts, "; "), true
}

// StyleMarkerLine is one contributing row of a StyleMarker: its id and its one-line marker.
type StyleMarkerLine struct {
	ID     int64
	Marker string
}
