// The pure rules of the memory writes (ported from `assistant/services_memoire.py` and its helpers):
// the stored vocabularies the parser closes over, the duplicate warning threshold of a new name, and
// the decision of a person reference that may back a write. The SQL lives in the store, the wording
// in the cmd layer.

//nolint:misspell // the stored vocabulary shared with Python is French, byte for byte
package core

import (
	"regexp"
	"time"
)

// PersonNatures are the stored natures of a person (`personne.nature`, the `--nature` choices).
var PersonNatures = []string{"humain", "machine", "liste"}

// TrustLevels are the stored trust levels (`confiance.niveau`, the `--level` choices).
var TrustLevels = []string{"a_qualifier", "moyenne", "haute"}

// FactSources are the stored sources of a person fact (`fait_personne.source`, the `--source` choices).
var FactSources = []string{"dit_titulaire", "referentiel", "observe", "deduit", "suppose"}

// TopicRepoSources are the stored sources of a topic-repository link (`sujet_depot.source`, the
// `--source` choices of `topic repo`): the reference data, the owner's statement, the assumption.
var TopicRepoSources = []string{"referentiel", "dit_titulaire", "suppose"}

// AliasOrigins are the stored origins of a person alias (`personne_alias.origine`, the `--origin` choices).
var AliasOrigins = []string{"dictee", "annuaire", "signature", "correction_titulaire", "import"}

// NoteAuthorValues are the stored authors of a note (`note.auteur`, the `--author` choices of
// `note add`): the assistant's word, the owner's.
var NoteAuthorValues = []string{"assistant", "titulaire"}

// OwnerNoteAuthor is the stored author of a note the owner wrote (`note.auteur`).
const OwnerNoteAuthor = "titulaire" //nolint:misspell // stored value, shared with Python

// NoteApprovalRequired says whether adding a note needs the owner's verified word before anything is
// written (`note_ajouter`): the approval is required of the owner's own note, never of the
// assistant's.
func NoteApprovalRequired(author string) bool { return author == OwnerNoteAuthor }

// DuplicateNameThreshold is the proximity above which a new person name warns of a possible
// duplicate (`personne_ajouter`: `noms.proximite(nom, pe["nom"]) >= 0.85`).
const DuplicateNameThreshold = 0.85

// ExactWriteScore is the score a fuzzy person reference must reach to back a write: an approximate
// match never does (`resoudre_personne(exact=True)` refuses below a perfect score).
const ExactWriteScore = 1.0

// WriteResolutionOK says whether a person resolution may back a write: an exact reference always, a
// fuzzy one only at a perfect score — a fact on the wrong person costs more than a refusal.
func WriteResolutionOK(fuzzy bool, score float64) bool { return !fuzzy || score >= ExactWriteScore }

// DeadlineInstant reads a date typed by the agent or the owner (`services_memoire.parse_instant`):
// a plain day is that local day at 9h, any other text is a human instant (a zone it carries stands).
// The answer is UTC ISO; a text that reads as none is an error the caller renders.
func DeadlineInstant(text string, loc *time.Location) (string, error) {
	trimmed := pythonStrip(text)
	if dateOnlyPattern.MatchString(trimmed) {
		parsed, err := time.ParseInLocation("2006-01-02", trimmed, locOrLocal(loc))
		if err != nil {
			return "", err
		}
		nine := time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 9, 0, 0, 0, locOrLocal(loc))
		return ToUTCISO(nine), nil
	}
	return HumanToUTCISO(trimmed, loc)
}

var dateOnlyPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
