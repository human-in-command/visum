// Mandates, approvals and phase as pure readings (ported from the read side of
// `assistant/noyau/regles.py` and `assistant/services_regles.py`): whether an approval is
// accepted, whether a proposal stands validated, the effective state of a mandate at an
// instant, when a review falls due, and what a phase asks in reports. No storage, no clock:
// every instant arrives with the call.

package core

import "time"

// Stored mandate states, shared with the Python schema byte for byte.
const (
	MandateStateProposed = "propose"
	MandateStateActive   = "actif"   //nolint:misspell // stored state shared with Python
	MandateStateRefused  = "refuse"  //nolint:misspell // stored state shared with Python
	MandateStateRevoked  = "revoque" //nolint:misspell // stored state shared with Python
	MandateStateExpired  = "expire"
)

// MandateStates are the five stored mandate states.
var MandateStates = []string{MandateStateProposed, MandateStateActive, MandateStateRefused, MandateStateRevoked, MandateStateExpired}

// ReviewDays is the monthly review delay of a mandate (the Python `REVUE_JOURS`).
const ReviewDays = 30

// Approval check statuses and sources, stored byte for byte.
const (
	ApprovalStatusVerified    = "verifiee"     //nolint:misspell // stored status shared with Python
	ApprovalStatusNotFound    = "introuvable"  //nolint:misspell // stored status shared with Python
	ApprovalStatusWrongAuthor = "auteur_faux"  //nolint:misspell // stored status shared with Python
	ApprovalStatusUnverified  = "non_verifiee" //nolint:misspell // stored status shared with Python
	ApprovalSourceDeclared    = "declaree"     //nolint:misspell // stored source shared with Python
)

// ApprovalCheckStatuses are the four stored check statuses of an approval.
var ApprovalCheckStatuses = []string{ApprovalStatusVerified, ApprovalStatusNotFound, ApprovalStatusWrongAuthor, ApprovalStatusUnverified}

// ApprovalEvidence is what a stored approval answers when asked whether it counts: present,
// its check status, and its source.
type ApprovalEvidence struct {
	Present     bool
	CheckStatus string
	Source      string
}

// ApprovalAccepted says whether an approval allows a write: a verified one always does; a
// declared one (free text, unchecked) does only when the verify mode is "none". With no mode
// given, only a verified approval counts, so a declared approval given earlier stops counting
// as soon as verification is on.
func ApprovalAccepted(ev ApprovalEvidence, verifyMode string) bool {
	if !ev.Present {
		return false
	}
	if ev.CheckStatus == ApprovalStatusVerified {
		return true
	}
	return verifyMode == "none" && ev.Source == ApprovalSourceDeclared
}

// MandateApprovalAccepted is ApprovalAccepted for the approval that backs a mandate, read from
// the joined check status and source columns.
func MandateApprovalAccepted(checkStatus, source, verifyMode string) bool {
	return ApprovalAccepted(ApprovalEvidence{Present: true, CheckStatus: checkStatus, Source: source}, verifyMode)
}

// ProposalDecision is a proposal as the validation check reads it: present, its state, and
// the owner's answer when one stands.
type ProposalDecision struct {
	Present bool
	State   string
	Answer  *string
}

// ProposalValidated says whether a proposal is decided by the owner (not refused, not already
// sent) on an accepted approval.
func ProposalValidated(dec ProposalDecision, ev ApprovalEvidence, verifyMode string) bool {
	if !dec.Present {
		return false
	}
	if dec.State != "decidee" && dec.State != "validee" { //nolint:misspell // stored states shared with Python
		return false
	}
	if dec.Answer != nil && (*dec.Answer == "refuse" || *dec.Answer == "sans_suite") { //nolint:misspell // stored answers shared with Python
		return false
	}
	return ApprovalAccepted(ev, verifyMode)
}

// MandateBasis is a mandate as the effective-state and review readings take it, with ""
// for an absent instant, as stored.
type MandateBasis struct {
	State      string
	ExpiresAt  string
	ActiveFrom string
	CreatedAt  string
}

// EffectiveMandateState is the state a reader sees at nowISO: an active mandate whose end
// date is reached already reads as expired, without anything being written. The comparison
// is lexical, on the stored UTC shape, as in Python.
func EffectiveMandateState(b MandateBasis, nowISO string) (string, bool) {
	if b.State == MandateStateActive && b.ExpiresAt != "" && b.ExpiresAt <= nowISO {
		return MandateStateExpired, true
	}
	return b.State, false
}

// LastReviewAt answers the last review instant of a mandate: the latest active entry of its
// state journal, else its activation instant, else its creation instant.
func LastReviewAt(stateTimes []string, b MandateBasis) string {
	latest := ""
	for _, at := range stateTimes {
		if at > latest {
			latest = at
		}
	}
	if latest != "" {
		return latest
	}
	if b.ActiveFrom != "" {
		return b.ActiveFrom
	}
	return b.CreatedAt
}

// MandateReviewDue says whether the last review is due: at or past ReviewDays before now.
// An unreadable stored instant is never due, so a bad row cannot nag forever.
func MandateReviewDue(lastReviewISO string, now time.Time) bool {
	parsed, err := ParseUTC(lastReviewISO)
	if err != nil {
		return false
	}
	return !parsed.After(now.AddDate(0, 0, -ReviewDays))
}

// PhaseReports says what automatic sends must be reported: after each, daily, or weekly.
type PhaseReports struct {
	AfterEach bool `json:"after_each"`
	Daily     bool `json:"daily"`
	Weekly    bool `json:"weekly"`
}

// Stored supervision values and phase names.
const (
	SupervisionAfterEach    = "compte_rendu_chaque" //nolint:misspell // stored value shared with Python
	SupervisionAtCheckpoint = "compte_rendu_point"  //nolint:misspell // stored value shared with Python
	SupervisionNone         = "aucun"               //nolint:misspell // stored value shared with Python
	SupervisionPerPhase     = "selon_phase"         //nolint:misspell // stored value shared with Python
	PhaseAdoption           = "adoption"
	PhaseCruise             = "croisiere" //nolint:misspell // stored value shared with Python
)

// PhaseReportsFor is the reporting rule of a phase, with a mandate setting winning over the
// phase: each send, at the checkpoint, or none; an unknown phase is the adoption phase.
func PhaseReportsFor(phase, supervision string) PhaseReports {
	switch supervision {
	case SupervisionAfterEach:
		return PhaseReports{AfterEach: true}
	case SupervisionAtCheckpoint:
		return PhaseReports{Daily: true}
	case SupervisionNone:
		return PhaseReports{}
	default:
		if phase == PhaseCruise {
			return PhaseReports{Weekly: true}
		}
		return PhaseReports{AfterEach: true, Daily: true}
	}
}

// ApprovalAuthorLabel renders a stored approval author in English, as the approval listing
// does; an unknown label stands as written.
func ApprovalAuthorLabel(stored string) string {
	switch stored {
	case "titulaire": //nolint:misspell // stored author label shared with Python
		return "owner"
	case "titulaire (notes)": //nolint:misspell // stored author label shared with Python
		return "owner (notes chat)"
	default:
		return stored
	}
}
