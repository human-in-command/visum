// Which check weighs an approval, and who may record the owner's answer to a proposal (#909). A key with a reach
// follows `[approval] verify` like any other key; a verified approval it cites gets a stricter check. Pure.

package core

// ApprovalControl is the check a given approval goes through.
type ApprovalControl int

const (
	// ControlDeclared records the words of the agent, unverified (`[approval] verify = none`).
	ControlDeclared ApprovalControl = iota
	// ControlNotes checks a message of the notes chat.
	ControlNotes
	// ControlScopedNotes is ControlNotes for a key with a reach: recent, used once, one refusal.
	ControlScopedNotes
	// ControlBridge checks a message read through the control bridge.
	ControlBridge
	// ControlScopedBridge is ControlBridge for a key with a reach: recent, used once, one refusal.
	ControlScopedBridge
)

// ApprovalControlFor is the check of one step of the plan, for a key with a reach (limited) or any other call.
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

// VerifyScopedBridgeApproval weighs the message of the control bridge a key with a reach cites: the owner's, said
// within ApprovalFreshness, never used before. Every other case answers the one refusal (ScopedApprovalRefusal).
func VerifyScopedBridgeApproval(check ApprovalCheck, used bool, now string, tr *Translator) error {
	if check.Status != ApprovalStatusVerified || used || !approvalFresh(ApprovalRow{SaidAt: &check.SaidAt}, now) {
		return ScopedApprovalRefusal(ApprovalAskBridge, tr)
	}
	return nil
}

// MayDecideProposal says whether by may record the owner's answer to a proposal created by the key creator (0: none).
// A call that governs and has no reach decides any; every other key decides only its own.
func MayDecideProposal(creator int64, by KeyCaller, limited bool) bool {
	return (by.Unrestricted() && !limited) || (by.ID != 0 && creator == by.ID)
}
