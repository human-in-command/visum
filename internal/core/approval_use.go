// The owner's approval behind every gated write is fresh and used once (#742), extending to every command the rule
// `ApprovalDecisionRefusals` already applies to proposals: a verified approval answering no question must have been
// said within ApprovalFreshness before the write, and an approval that already authorized a write authorizes no
// other. A declared approval (`[approval] verify = none`) is left as it is: nothing about it can be checked. Pure:
// the stored approval, whether it was already used and the instant of the write arrive with the call.

package core

import "time"

// ApprovalFreshness is how long a verified approval that answers no question stays valid: the owner's message must be
// at most this old when the write it authorizes runs.
const ApprovalFreshness = 24 * time.Hour

// approvalFresh reports an approval said at most ApprovalFreshness before now. A missing or unreadable instant proves
// nothing: false.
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

// ApprovalUseRefusals are the refusals of a verified approval authorizing a write at now that answers no question:
// too old (`approval_predates`), or already used by another write (`approval_already_used`). A declared approval gets
// none: under `[approval] verify = none` nothing changes.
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
