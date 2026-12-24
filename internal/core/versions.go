// Pure: no database, I/O or clock.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const VersionThreshold = 3

// Runes a previous value is cut to in a marker.
const MaxVersionValue = 50

// Max steps of a chain walk: a cycle or a huge chain stops here.
const versionWalkLimit = 100

var whitespaceRun = regexp.MustCompile(`\s+`)

// An empty step renders as "-".
type VersionStep struct {
	Values []string
}

func NewVersionStep(value string) VersionStep { return VersionStep{Values: []string{value}} }

// 0 in ReplacesID: no replaced row, the oldest reachable one.
type VersionRow struct {
	ID         int64
	Value      string
	ReplacesID int64
}

type HistoryRow struct {
	LineID int64
	After  string // apres: "lecon:<id>" when the lesson was replaced
}

// An enum holding "inconnu" is left out of the summary.
type StyleRow struct {
	Tutoiement string
	Registre   string
	Longueur   string
	Emojis     string
	Langue     string
	Opening    string
	Closing    string
	Notes      string
	Status     string
}

func flattenVersion(value string) string {
	return strings.TrimSpace(whitespaceRun.ReplaceAllString(value, " "))
}

// The limit counts runes, never cutting one in two; an empty step renders as "-".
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

// maxValue counts runes, per previous value.
func VersionMarker(chain []VersionStep, maxValue int) (string, bool) {
	if len(chain) < VersionThreshold {
		return "", false
	}
	return fmt.Sprintf("v%d (n-1: %s, n-2: %s)", len(chain),
		TruncateVersion(chain[1], maxValue), TruncateVersion(chain[2], maxValue)), true
}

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

// Before migration 37, a lesson's replacement was recorded only in history rows (apres "lecon:<id>").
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

func styleValueEnglish(value string) string {
	if name, ok := styleValueNames[value]; ok {
		return name
	}
	return value
}

// "-" for an empty row.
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

type StyleMarkerLine struct {
	ID     int64
	Marker string
}
