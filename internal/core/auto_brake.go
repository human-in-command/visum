// The brake of the automatic sends at the reservation. The facts of a send are read before the reads at its source,
// which take time: the switches, the key and the mandate are read again in the transaction that reserves it, so that
// nothing is reserved once `auto suspend` has answered. A send the owner agreed to is not weighed here. Pure.

package core

// BrakeFacts are what the reservation of an automatic send reads again.
type BrakeFacts struct {
	Suspension  AutoSuspension
	KeyRevoked  bool // the client key of the call was revoked since it was let in
	MandateID   *int64
	Mandate     *MandateEvidence // nil when it is gone, or no longer serves the key
	InactiveKey string           // the message of a mandate that no longer stands, for this action
	Now         string
}

// BrakeRefusal is nil when the send may still be reserved.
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
