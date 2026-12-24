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

var MandateStates = []string{MandateStateProposed, MandateStateActive, MandateStateRefused, MandateStateRevoked, MandateStateExpired}

// In days: the monthly review delay of a mandate.
const ReviewDays = 30

// Approval check statuses and sources, stored byte for byte.
const (
	ApprovalStatusVerified    = "verifiee"     //nolint:misspell // stored status shared with Python
	ApprovalStatusNotFound    = "introuvable"  //nolint:misspell // stored status shared with Python
	ApprovalStatusWrongAuthor = "auteur_faux"  //nolint:misspell // stored status shared with Python
	ApprovalStatusUnverified  = "non_verifiee" //nolint:misspell // stored status shared with Python
	ApprovalSourceDeclared    = "declaree"     //nolint:misspell // stored source shared with Python
)

var ApprovalCheckStatuses = []string{ApprovalStatusVerified, ApprovalStatusNotFound, ApprovalStatusWrongAuthor, ApprovalStatusUnverified}

type ApprovalEvidence struct {
	Present     bool
	CheckStatus string
	Source      string
}

// A declared approval (free text, unchecked) counts only when the verify mode is "none"; with no mode, only a verified one does.
func ApprovalAccepted(ev ApprovalEvidence, verifyMode string) bool {
	if !ev.Present {
		return false
	}
	if ev.CheckStatus == ApprovalStatusVerified {
		return true
	}
	return verifyMode == "none" && ev.Source == ApprovalSourceDeclared
}

func MandateApprovalAccepted(checkStatus, source, verifyMode string) bool {
	return ApprovalAccepted(ApprovalEvidence{Present: true, CheckStatus: checkStatus, Source: source}, verifyMode)
}

type ProposalDecision struct {
	Present bool
	State   string
	Answer  *string
}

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

// "" is an absent instant, as stored.
type MandateBasis struct {
	State      string
	ExpiresAt  string
	ActiveFrom string
	CreatedAt  string
}

// Compares instants as text: the stored UTC shape makes that order correct, as in Python.
func EffectiveMandateState(b MandateBasis, nowISO string) (string, bool) {
	if b.State == MandateStateActive && b.ExpiresAt != "" && b.ExpiresAt <= nowISO {
		return MandateStateExpired, true
	}
	return b.State, false
}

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

// An unreadable stored instant is never due, so a bad row cannot nag forever.
func MandateReviewDue(lastReviewISO string, now time.Time) bool {
	parsed, err := ParseUTC(lastReviewISO)
	if err != nil {
		return false
	}
	return !parsed.After(now.AddDate(0, 0, -ReviewDays))
}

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

// An unknown phase is the adoption phase.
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
