// A verified approval that answers no question must be fresh and is used once (#742); a declared one is left alone.

package core

import "time"

// Maximum age of the owner's message when the write it authorizes runs.
const ApprovalFreshness = 24 * time.Hour

// A missing or unreadable instant proves nothing: false.
func approvalFresh(r ApprovalRow, now string) bool {
	if r.SaidAt == nil {
		return false
	}
	said, err := ParseUTC(*r.SaidAt)
	if err != nil {
		return false
	}
	at, err := ParseUTC(now)
	if err != nil {
		return false
	}
	return at.Sub(said) <= ApprovalFreshness
}

// A declared approval gets none: under verify = none nothing changes.
func ApprovalUseRefusals(r ApprovalRow, alreadyUsed bool, now string, tr *Translator) []Refusal {
	refusals := []Refusal{}
	if r.IsDeclared() {
		return refusals
	}
	rule := tr.T("regle.parole_titulaire")
	if !approvalFresh(r, now) {
		said := "?"
		if r.SaidAt != nil && *r.SaidAt != "" {
			said = *r.SaidAt
		}
		refusals = append(refusals, Refusal{Code: CodeApprovalPredates, Rule: rule,
			Reason: tr.T("refus.parole.perimee", StringParam("dite_le", said),
				IntParam("heures", int64(ApprovalFreshness/time.Hour)))})
	}
	if alreadyUsed {
		refusals = append(refusals, Refusal{Code: CodeApprovalAlreadyUsed, Rule: rule,
			Reason: tr.T("refus.parole.deja_servie")})
	}
	return refusals
}
