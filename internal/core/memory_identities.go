// Identifiers attached to a person by name alone (ported from
// `assistant/noyau/identites.py`): before the identifier attachment, collection linked an
// unknown account or address to the person of the same name, with one history line (table
// « personne », field « identite_rattachee », value « graph:type »). Those attachments
// stay: the agent rereads them here, confirms or removes them. Pure: journal rows and
// identities in, the linked-by-name set out.

package core

import "math"

// The history fields and decisions of a by-name attachment (`identites.CHAMP` and friends).
const (
	IdentityAttachedField = "identite_rattachee"
	IdentityDecisionField = "lien_par_le_nom"
	IdentityConfirmed     = "confirme"
	IdentityRemoved       = "retire"
	IdentityLinkedByName  = "lien_par_le_nom"
)

// IdentityNameToleranceSeconds is how far apart the identity and its history line may be
// written: in the same second, with a margin (`identites.TOLERANCE_S`).
const IdentityNameToleranceSeconds = 60

// legacyIdentityTypes renames the types that were called otherwise (« aad_id » was
// « compte_id »).
var legacyIdentityTypes = map[string]string{"aad_id": "compte_id"}

// IdentityJournalRow is one history line of the attached-by-name field: the person line it
// names, the value written (after), and when.
type IdentityJournalRow struct {
	LineID int64
	After  string
	At     string // le, UTC ISO
}

// IdentityLinkRow is one current identity as the by-name search reads it.
type IdentityLinkRow struct {
	ID        int64
	PersonID  int64
	Type      string
	CreatedAt string // cree_le, UTC ISO
}

// FinalPersonID walks merges (absorbed to kept) to the person who carries the card today
// (`fusion.personne_finale`): a loop never hangs.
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

// IdentitiesLinkedByName answers the ids of the identities collection attached by name alone
// (`identites.rattachees_par_le_nom`): a journal line names the identity of this type, on this
// person (merges followed), born at the same instant (within tolerance). The closest match of
// each line wins. An unparseable instant never matches: a bad stored value must not attach a
// name.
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

// KnownFactAttributes are the person-fact attributes the code reads by name
// (`services_memoire.ATTRIBUTS_CONNUS`): function and organisation feed the pre-flight, the
// rest are free text stored as given.
var KnownFactAttributes = []string{"fonction", "organisation", "entite", "lien_titulaire", "consigne", "regles_assistant"}

// factAttributeEnglish names a known attribute in English (the `values` of names.json).
var factAttributeEnglish = map[string]string{
	"fonction":         "function",
	"organisation":     "organization",
	"entite":           "entity",
	"lien_titulaire":   "owner_link",
	"consigne":         "instruction",
	"regles_assistant": "assistant_rules",
}

// FactAttributeEnglish is the public name of a known fact attribute (`_nom_attribut_historique`):
// a free attribute keeps its spelling.
func FactAttributeEnglish(attribute string) string {
	if english, ok := factAttributeEnglish[attribute]; ok {
		return english
	}
	return attribute
}

// FactAttributeInternal reads a public attribute name back to its stored one
// (`attribut_interne`): « function » reads « fonction »; a free name passes as given.
func FactAttributeInternal(name string) string {
	for stored, english := range factAttributeEnglish {
		if english == name {
			return stored
		}
	}
	return name
}

// trustLevelEnglish names a stored trust level in English (the `values` of names.json).
var trustLevelEnglish = map[string]string{
	"a_qualifier": "to_qualify",
	"moyenne":     "medium",
	"haute":       "high",
}

// TrustLevelEnglish is the public name of a stored trust level, unchanged when unknown.
func TrustLevelEnglish(level string) string {
	if english, ok := trustLevelEnglish[level]; ok {
		return english
	}
	return level
}
