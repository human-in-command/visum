// A key with a reach writes only to a conversation and through an account of its reach (#794).
// A target out of reach answers as a missing one; an approval it cites answers accepted or refused, nothing more.
// A cap refusal gives no number.

package core

import (
	"sort"
	"strings"
)

// Nil conversation: none yet. Nil account: no account names the connector.
type WriteTarget struct {
	Conversation *ReachChannel
	Sends        bool
	Account      *Compte
}

// A nil reach, an unrestricted key or open mode, allows everything.
func WriteReach(r *Reach, t WriteTarget) error {
	if r == nil {
		return nil
	}
	if t.Conversation == nil && !t.Sends {
		return outsideReachWrite(r)
	}
	if t.Conversation != nil && !r.holdsPlace(t.Conversation.AccountID, t.Conversation.SpaceID) {
		return outsideReachWrite(r)
	}
	if t.Sends && !r.HoldsSource(t.Account) {
		return outsideReachWrite(r)
	}
	return nil
}

// The same refusal whether the target is out of reach or does not exist.
func WriteTargetFound(r *Reach, found bool) error {
	if r == nil || found {
		return nil
	}
	return outsideReachWrite(r)
}

// Its text depends on the reach alone, never on the target.
func outsideReachWrite(r *Reach) error {
	accounts := make([]string, 0, len(r.AccountSlugs))
	for slug := range r.AccountSlugs {
		accounts = append(accounts, slug)
	}
	sort.Strings(accounts)
	named := "none"
	if len(accounts) > 0 {
		named = strings.Join(accounts, ", ")
	}
	return OutsideReachError("the target of this write, or the account it would leave through, is not in the reach of " +
		"the client key (or does not exist); stay within the accounts it reaches: " + named)
}

// Rules of an unseen contact make the mode stricter, never looser, and explain nothing of that contact.
func HeldByUnseen(seen, whole SendMode) SendMode {
	out := seen
	if whole.CommitmentMandateID == nil {
		out.CommitmentMandateID = nil
	}
	if sendRank(whole.Send) >= sendRank(seen.Send) {
		if whole.Send == SendNever && seen.Send == SendNever && !whole.neverDefault {
			out.neverDefault, out.held, out.heldRuleID = false, true, nil
		}
		return out
	}
	out.Send, out.MandateID, out.CommitmentMandateID = whole.Send, nil, nil
	out.Explanation = []string{"a rule of the owner on a recipient applies"}
	out.neverDefault, out.held, out.heldRuleID = whole.neverDefault, true, nil
	return out
}

func TrialReachAccount(r *Reach, accounts []ReachAccount, asked string) (ReachAccount, bool) {
	held := []ReachAccount{}
	for _, a := range accounts {
		if r.Accounts[a.ID] {
			held = append(held, a)
		}
	}
	if strings.TrimSpace(asked) != "" {
		held = ResolveReachAccountRef(held, asked)
		if len(held) != 1 {
			return ReachAccount{}, false
		}
	}
	if len(held) == 0 {
		return ReachAccount{}, false
	}
	return held[0], true
}

// No count, cap or instant: those are figures of the whole installation.
func ScopedCapRefusals(refusals []Refusal, tr *Translator) []Refusal {
	out := make([]Refusal, len(refusals))
	for i, r := range refusals {
		r.Reason = tr.T("regles.auto_send_cap_scoped")
		out[i] = r
	}
	return out
}

// Every failure gives the same refusal, which shows nothing of the message.
func VerifyScopedApproval(msg *NotesMessage, used bool, now string, tr *Translator) (ApprovalCheck, error) {
	check := VerifyNotesApproval(msg, tr)
	if check.Status != ApprovalStatusVerified || used || !approvalFresh(ApprovalRow{SaidAt: &msg.ReceivedAt}, now) {
		return ApprovalCheck{}, ScopedApprovalRefusal(ApprovalCheckNotes, tr)
	}
	return check, nil
}

// Its fix follows the [approval] verify check, never the cause of the refusal.
func ScopedApprovalRefusal(step ApprovalStep, tr *Translator) error {
	var fix string
	switch step {
	case ApprovalDeclare:
		fix = tr.T("refus.parole.portee_refusee_fix_declaree")
	case ApprovalCheckNotes:
		fix = tr.T("refus.parole.portee_refusee_fix_notes")
	case ApprovalAskBridge:
		// the bridge fix names a silent bridge, so that the agent does not ask the owner again for nothing
		fix = tr.T("refus.parole.portee_refusee_fix")
	}
	return NewRefusals(Refusal{Code: CodeApprovalUnverified, Reason: tr.T("refus.parole.portee_refusee"),
		Rule: tr.T("regle.parole_titulaire"), Fix: &fix})
}
