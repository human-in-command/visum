//nolint:misspell // the stored vocabulary shared with Python is French, byte for byte
package core

import (
	"regexp"
	"strings"
	"time"
)

var PersonNatures = []string{"humain", "machine", "liste"}

var TrustLevels = []string{"a_qualifier", "moyenne", "haute"}

var FactSources = []string{"dit_titulaire", "referentiel", "observe", "deduit", "suppose"}

var TopicRepoSources = []string{"referentiel", "dit_titulaire", "suppose"}

var AliasOrigins = []string{"dictee", "annuaire", "signature", "correction_titulaire", "import"}

var NoteAuthorValues = []string{"assistant", "titulaire"}

const OwnerNoteAuthor = "titulaire" //nolint:misspell // stored value, shared with Python

// The owner's own note needs their verified word before anything is written; the assistant's never does.
func NoteApprovalRequired(author string) bool { return author == OwnerNoteAuthor }

func NoteStatedByOwner(source string) bool {
	source = strings.TrimSpace(source)
	return source == "stated_by_owner" || source == RuleSourceOwnerStated
}

const DuplicateNameThreshold = 0.85

// A fuzzy person reference backs a write only at this score: an approximate match never does.
const ExactWriteScore = 1.0

// A fuzzy reference backs a write only at a perfect score: a fact on the wrong person costs more than a refusal.
func WriteResolutionOK(fuzzy bool, score float64) bool { return !fuzzy || score >= ExactWriteScore }

// A plain day means 9h on that local day; a zone the text carries stands. The answer is UTC ISO.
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
