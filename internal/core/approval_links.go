// The owner's approval tied to what it decides (ported from `refus_liaison_decision` and `refus_liaison_surcharge`
// of `assistant/paroles.py`): an approval that answers a proposal must follow the question and, from the
// bridge, from the owner's thread; an approval is used once. Pure: the stored approval, the owner's thread and the
// question instant arrive with the call.

package core

import "strconv"

// approvalAfter reports an approval said strictly after the question (`_posterieure`). A missing or unreadable
// instant proves nothing: false.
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

// ApprovalDecisionRefusals are the refusals of an approval deciding a proposal asked at questionAt. A declared
// approval has no thread and no instant to check; a verified one must follow the question and, from the
// bridge, from the owner's thread. An approval already used for another decision is refused in every mode.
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

// ApprovalOverrideRefusals are the refusals of an approval authorizing a signature-mark override: from the
// bridge, it must be given in the owner's thread; it is used once. Each reads code, rule, reason, as
// `refus_liaison_surcharge` writes them.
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
