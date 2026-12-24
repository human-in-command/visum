// Identities attached to a person by name alone, before identifier attachment existed.
// They are kept as they are: the agent rereads them and confirms or removes them. Pure.

package core

import "math"

const (
	IdentityAttachedField = "identite_rattachee" //nolint:misspell // SQLite field name shared with Python
	IdentityDecisionField = "lien_par_le_nom"
	IdentityConfirmed     = "confirme"
	IdentityRemoved       = "retire"
	IdentityLinkedByName  = "lien_par_le_nom"
)

// Tolerance in seconds between the identity and its history line.
const IdentityNameToleranceSeconds = 60

// Legacy type names still in stored history: aad_id was compte_id.
var legacyIdentityTypes = map[string]string{"aad_id": "compte_id"}

type IdentityJournalRow struct {
	LineID int64
	After  string
	At     string // le, UTC ISO
}

type IdentityLinkRow struct {
	ID        int64
	PersonID  int64
	Type      string
	CreatedAt string // cree_le, UTC ISO
}

// A loop in merges never hangs.
func FinalPersonID(personID int64, merges map[int64]int64) int64 {
	seen := map[int64]bool{}
	for {
		next, ok := merges[personID]
		if !ok || seen[personID] {
			return personID
		}
		seen[personID] = true
		personID = next
	}
}

// An unparseable instant never matches: a bad stored value must not attach a name.
func IdentitiesLinkedByName(journal []IdentityJournalRow, identities []IdentityLinkRow, merges map[int64]int64) map[int64]bool {
	found := map[int64]bool{}
	for _, line := range journal {
		kind := line.After
		if i := lastColon(kind); i >= 0 {
			kind = kind[i+1:]
		}
		if renamed, ok := legacyIdentityTypes[kind]; ok {
			kind = renamed
		}
		person := FinalPersonID(line.LineID, merges)
		at, err := ParseUTC(line.At)
		if err != nil {
			continue
		}
		bestGap := math.Inf(1)
		var bestID int64
		for _, ident := range identities {
			if ident.Type != kind || FinalPersonID(ident.PersonID, merges) != person {
				continue
			}
			created, err := ParseUTC(ident.CreatedAt)
			if err != nil {
				continue
			}
			gap := math.Abs(created.Sub(at).Seconds())
			if gap <= IdentityNameToleranceSeconds && (gap < bestGap || (gap == bestGap && ident.ID < bestID)) {
				bestGap, bestID = gap, ident.ID
			}
		}
		if bestID != 0 {
			found[bestID] = true
		}
	}
	return found
}

func lastColon(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ':' {
			return i
		}
	}
	return -1
}

var KnownFactAttributes = []string{"fonction", "organisation", "entite", "lien_titulaire", "consigne", "regles_assistant"}

var factAttributeEnglish = map[string]string{
	"fonction":         "function",
	"organisation":     "organization",
	"entite":           "entity",
	"lien_titulaire":   "owner_link",
	"consigne":         "instruction",
	"regles_assistant": "assistant_rules",
}

func FactAttributeEnglish(attribute string) string {
	if english, ok := factAttributeEnglish[attribute]; ok {
		return english
	}
	return attribute
}

func FactAttributeInternal(name string) string {
	for stored, english := range factAttributeEnglish {
		if english == name {
			return stored
		}
	}
	return name
}

var trustLevelEnglish = map[string]string{
	"a_qualifier": "to_qualify",
	"moyenne":     "medium",
	"haute":       "high",
}

func TrustLevelEnglish(level string) string {
	if english, ok := trustLevelEnglish[level]; ok {
		return english
	}
	return level
}
