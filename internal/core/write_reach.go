// What a client key with a reach may write (#794). Its writes are opened leaf by leaf; each opened write goes only to
// a conversation of the reach, leaves only through an account of the reach, and a target out of reach answers as a
// missing one. An approval it cites answers accepted or refused, nothing more, and a cap refusal gives no number.
// Pure: the reach, the target and the stored facts arrive with the call.

package core

import (
	"sort"
	"strings"
)

// WriteTarget is what one write goes to: the conversation it is written in, nil when there is none yet, and whether
// something leaves through an account, with the account the call resolved, nil when no account names the connector.
type WriteTarget struct {
	Conversation *ReachChannel
	Sends        bool
	Account      *Compte
}

// WriteReach refuses a write whose target the reach does not hold: a conversation out of reach, or with no account
// nor space; a send through an account out of reach or through none; a write that names neither. A nil reach, an
// unrestricted key or open mode, allows everything.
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

// WriteTargetFound refuses, for a key with a reach, a target the cut reads do not show: the same refusal whether it
// is out of reach or does not exist.
func WriteTargetFound(r *Reach, found bool) error {
	if r == nil || found {
		return nil
	}
	return outsideReachWrite(r)
}

// outsideReachWrite is the one refusal of a write out of reach. Its text depends on the reach alone, never on the
// target, and names the accounts the key reaches so that the caller can correct the call.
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

// HeldByUnseen is the send mode of a call some of whose recipients are out of its reach: seen resolves the contacts it
// sees, whole all of them. The rules of an unseen contact make the mode stricter and never looser, and the answer
// explains nothing of that contact.
func HeldByUnseen(seen, whole SendMode) SendMode {
	out := seen
	if whole.CommitmentMandateID == nil {
		out.CommitmentMandateID = nil
	}
	if sendRank(whole.Send) >= sendRank(seen.Send) {
		return out
	}
	out.Send, out.MandateID, out.CommitmentMandateID = whole.Send, nil, nil
	out.Explanation = []string{"a rule of the owner on a recipient applies"}
	return out
}

// TrialReachAccount is the account a key with a reach writes through in a trial database, whose configuration names
// none of the database's: the one asked for when the reach holds it, else, none asked, the first of the reach.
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

// ScopedCapRefusals are the cap refusals as a key with a reach reads them: the same codes, with no count, cap or
// instant, which are figures of the whole installation.
func ScopedCapRefusals(refusals []Refusal, tr *Translator) []Refusal {
	out := make([]Refusal, len(refusals))
	for i, r := range refusals {
		r.Reason = tr.T("regles.auto_send_cap_scoped")
		out[i] = r
	}
	return out
}

// VerifyScopedApproval weighs the message of the notes chat a key with a reach cites: the owner's own message there,
// said within ApprovalFreshness, never used before. A missing message, another author, another conversation, an old
// or a used one all answer the same refusal, which shows nothing of the message.
func VerifyScopedApproval(msg *NotesMessage, used bool, now string, tr *Translator) (ApprovalCheck, error) {
	check := VerifyNotesApproval(msg, tr)
	if check.Status != ApprovalStatusVerified || used || !approvalFresh(ApprovalRow{SaidAt: &msg.ReceivedAt}, now) {
		return ApprovalCheck{}, ScopedApprovalRefusal(ApprovalCheckNotes, tr)
	}
	return check, nil
}

// ScopedApprovalRefusal is the one refusal of an approval cited by a key with a reach. Its fix follows the check the
// setting `[approval] verify` asks for (step), never the cause of the refusal.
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
