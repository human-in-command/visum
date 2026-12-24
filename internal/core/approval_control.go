// A key with a reach follows [approval] verify, with a stricter check on a verified approval (#909).

package core

type ApprovalControl int

const (
	ControlDeclared ApprovalControl = iota
	ControlNotes
	// ControlNotes for a key with a reach: recent, used once, one refusal.
	ControlScopedNotes
	ControlBridge
	// ControlBridge for a key with a reach: recent, used once, one refusal.
	ControlScopedBridge
)

func ApprovalControlFor(limited bool, step ApprovalStep) ApprovalControl {
	switch {
	case step == ApprovalCheckNotes && limited:
		return ControlScopedNotes
	case step == ApprovalCheckNotes:
		return ControlNotes
	case step == ApprovalAskBridge && limited:
		return ControlScopedBridge
	case step == ApprovalAskBridge:
		return ControlBridge
	}
	return ControlDeclared
}

// Passes only the owner's message, said within ApprovalFreshness and never used before.
// Anything else gets the one refusal (ScopedApprovalRefusal).
func VerifyScopedBridgeApproval(check ApprovalCheck, used bool, now string, tr *Translator) error {
	if check.Status != ApprovalStatusVerified || used || !approvalFresh(ApprovalRow{SaidAt: &check.SaidAt}, now) {
		return ScopedApprovalRefusal(ApprovalAskBridge, tr)
	}
	return nil
}

// 0 creator means no key. A governing key without a reach decides any proposal; other keys only their own.
func MayDecideProposal(creator int64, by KeyCaller, limited bool) bool {
	return (by.Unrestricted() && !limited) || (by.ID != 0 && creator == by.ID)
}
