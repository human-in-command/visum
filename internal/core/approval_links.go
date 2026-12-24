package core

import "strconv"

// A missing or unreadable instant proves nothing: false.
func approvalAfter(r ApprovalRow, questionAt string) bool {
	if r.SaidAt == nil {
		return false
	}
	said, err := ParseUTC(*r.SaidAt)
	if err != nil {
		return false
	}
	asked, err := ParseUTC(questionAt)
	if err != nil {
		return false
	}
	return said.After(asked)
}

// An approval already used for another decision is refused in every mode.
func ApprovalDecisionRefusals(r ApprovalRow, ownerThread string, alreadyUsed bool, questionAt string,
	tr *Translator) []Refusal {
	refusals := []Refusal{}
	rule := tr.T("regle.parole_liaison")
	if !r.IsDeclared() {
		notes := r.WithoutThread()
		thread := strconv.FormatInt(r.Thread, 10)
		switch {
		case !notes && thread != ownerThread:
			refusals = append(refusals, Refusal{Code: CodeApprovalOutsideThread, Rule: rule,
				Reason: tr.T("refus.parole.hors_fil", StringParam("fil", thread),
					StringParam("fil_titulaire", ownerThread))})
		case !approvalAfter(r, questionAt):
			key := "refus.parole.anterieure_pont"
			if notes {
				key = "refus.parole.anterieure_notes"
			}
			said := "?"
			if r.SaidAt != nil && *r.SaidAt != "" {
				said = *r.SaidAt
			}
			refusals = append(refusals, Refusal{Code: CodeApprovalPredates, Rule: rule,
				Reason: tr.T(key, StringParam("dite_le", said), StringParam("question_le", questionAt))})
		}
	}
	if alreadyUsed {
		refusals = append(refusals, Refusal{Code: CodeApprovalAlreadyUsed, Rule: rule,
			Reason: tr.T("refus.parole.deja_utilisee")})
	}
	return refusals
}

// From the bridge, the approval must be given in the owner's thread; it is used once.
func ApprovalOverrideRefusals(r ApprovalRow, ownerThread string, alreadyUsed bool, tr *Translator) []Refusal {
	refusals := []Refusal{}
	rule := tr.T("regle.parole_surcharge")
	if thread := strconv.FormatInt(r.Thread, 10); !r.WithoutThread() && thread != ownerThread {
		refusals = append(refusals, Refusal{Code: CodeApprovalOutsideThread, Rule: rule, RuleFirst: true,
			Reason: tr.T("refus.parole.hors_fil_surcharge", StringParam("fil", thread),
				StringParam("fil_titulaire", ownerThread))})
	}
	if alreadyUsed {
		refusals = append(refusals, Refusal{Code: CodeApprovalAlreadyUsed, Rule: rule, RuleFirst: true,
			Reason: tr.T("refus.parole.deja_utilisee_surcharge")})
	}
	return refusals
}
