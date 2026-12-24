// Read again in the reserving transaction, so nothing is reserved once `auto suspend` has answered.
// A send the owner agreed to is not weighed here.

package core

type BrakeFacts struct {
	Suspension  AutoSuspension
	KeyRevoked  bool
	MandateID   *int64
	Mandate     *MandateEvidence // nil when it is gone, or no longer serves the key
	InactiveKey string
	Now         string
}

// Nil when the send may still be reserved.
func BrakeRefusal(f BrakeFacts, tr *Translator) error {
	if f.KeyRevoked {
		return &AppError{Code: codeClientKeyInvalid, Reason: "the client key matches no active key"}
	}
	refusals := []Refusal{}
	if f.Suspension.On() {
		refusals = append(refusals, suspendedRefusal(tr))
	}
	if f.MandateID != nil && !mandateStands(f.Mandate, f.Now) {
		refusals = append(refusals, Refusal{Code: CodeInactiveMandate, Reason: tr.T(f.InactiveKey),
			Rule: tr.T("rule_label.mandate")})
	}
	if len(refusals) == 0 {
		return nil
	}
	return NewRefusals(refusals...)
}
