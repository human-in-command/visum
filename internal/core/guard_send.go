// The outbound guardrails (ported from `controler_envoi`, `controler_reaction` and `controler_agenda` of
// `assistant/noyau/regles.py`): every reason why a message, a reaction or a calendar write may not leave. Pure: what
// the caller read arrives in the request, the answer is the list of every refusal that applies, and an empty list is
// the only authorization.
//
// The zero value of a request refuses: a field the caller forgot reads as "not proven". Where Python lets a missing
// value pass (no current instant to compare an expiry with, an unknown kind of target, a refused approval the caller
// must report itself), this file refuses.

package core

import (
	"fmt"
	"sort"
	"strings"
)

// The kinds of target of a send, shared with the Python module byte for byte.
const (
	TargetChat  = "chat"
	TargetGroup = "canal_groupe" //nolint:misspell // stored target kind shared with Python
	TargetMail  = "mail"
)

// The proposal states the send guardrail tells apart, as stored.
const (
	ProposalStateOpen      = "ouverte"    //nolint:misspell // stored state shared with Python
	ProposalStateDecided   = "decidee"    //nolint:misspell // stored state shared with Python
	ProposalStateValidated = "validee"    //nolint:misspell // stored state shared with Python
	ProposalStateSent      = "envoyee"    //nolint:misspell // stored state shared with Python
	ProposalStateDropped   = "abandonnee" //nolint:misspell // stored state shared with Python
)

// MandateEvidence is the mandate a resolved mode names, as the automatic way checks it: its stored state, its end
// ("" when it has none), and the approval that backs it with its check status and its source.
type MandateEvidence struct {
	State          string
	ExpiresAt      string
	ApprovalID     *int64
	ApprovalStatus string
	ApprovalSource string
}

// MemberEvidence is who is in the conversation and who is meant to be. Reread says the members were read again at the
// source: without it, Seen proves nothing. ConfirmedAtPreflight marks a group with no exact-members guard, whose
// expected members are the ones a pre-flight confirmed; ExpectedKnown says whether that confirmation exists. A chat
// with no exact-members guard (TargetChat) is checked as one-to-one unless NewConversation says this very send opens
// it, so there is nobody to read again yet; OneToOne adds that check to a one-to-one chat that has a guard.
type MemberEvidence struct {
	OneToOne             bool
	NewConversation      bool
	Reread               bool
	Seen                 []string
	ConfirmedAtPreflight bool
	ExpectedKnown        bool
	Expected             []string
}

// SendRequest is one message or mail about to leave, with everything the guardrail weighs.
type SendRequest struct {
	Mode              SendMode
	AutoSuspended     bool
	TargetKind        string // TargetChat, TargetGroup or TargetMail
	TargetSealed      bool   // the target is sealed: refuse person_sealed regardless of mandates
	Proposal          ProposalDecision
	Approval          ApprovalEvidence
	Mandate           *MandateEvidence
	VerifyMode        string // `[approval] verify`: only "none" accepts a declared approval
	Now               string // UTC ISO
	MailToOwner       bool   // the mail goes to the owner alone
	Members           MemberEvidence
	ForbiddenTerms    []string
	Text              string
	UnreadAttachments int
}

// ActionRequest is a reaction or a calendar write about to leave: no text, no mark, no proposal. ApprovalRefusal is
// the refusal of an approval that was given and that the gate turned down: it stands in the answer in place of a
// missing approval, so a refused approval can never read as an authorization.
type ActionRequest struct {
	Mode            SendMode
	AutoSuspended   bool
	Approval        ApprovalEvidence
	ApprovalRefusal *Refusal
	Mandate         *MandateEvidence
	VerifyMode      string
	Now             string
	TargetKind      string         // read for a reaction only
	TargetSealed    bool           // the target is sealed: refuse person_sealed regardless of mandates
	Members         MemberEvidence // read for a reaction only
}

// modeRuleName names the matrix rule that decided, or the default of the matrix.
func modeRuleName(tr *Translator, mode SendMode, defaultKey string) string {
	if mode.RuleID != nil && *mode.RuleID != 0 {
		return fmt.Sprintf("regle_mode %d", *mode.RuleID) //nolint:misspell // rule name shared with Python
	}
	return tr.T(defaultKey)
}

// mandateStands says whether a mandate is active at nowISO. An end that is reached, unreadable, or that no current
// instant can be compared with, is an end reached.
func mandateStands(m *MandateEvidence, nowISO string) bool {
	if m == nil {
		return false
	}
	state, _ := EffectiveMandateState(MandateBasis{State: m.State, ExpiresAt: m.ExpiresAt}, nowISO)
	if state != MandateStateActive {
		return false
	}
	if m.ExpiresAt == "" {
		return true
	}
	end, endErr := ParseUTC(m.ExpiresAt)
	now, nowErr := ParseUTC(nowISO)
	return endErr == nil && nowErr == nil && now.Before(end)
}

// mandateRefusals checks the automatic way: an active mandate, backed by an approval that counts.
func mandateRefusals(tr *Translator, m *MandateEvidence, verifyMode, nowISO, inactiveKey, ruleName string) []Refusal {
	refusals := []Refusal{}
	if !mandateStands(m, nowISO) {
		refusals = append(refusals, Refusal{Code: CodeInactiveMandate, Reason: tr.T(inactiveKey), Rule: ruleName})
	}
	switch {
	case m == nil || m.ApprovalID == nil || *m.ApprovalID == 0:
		refusals = append(refusals, Refusal{Code: CodeMandateWithoutApproval, Reason: tr.T("regles.mandat_sans_parole"), Rule: "mandat"})
	case !MandateApprovalAccepted(m.ApprovalStatus, m.ApprovalSource, verifyMode):
		refusals = append(refusals, Refusal{Code: CodeMandateApprovalUnverified, Reason: tr.T("regles.mandat_parole_non_verifiee"), Rule: "mandat"})
	}
	return refusals
}

// suspendedRefusal is the refusal of the kill switch.
func suspendedRefusal(tr *Translator) Refusal {
	return Refusal{Code: CodeAutoSuspended, Reason: tr.T("regles.auto_suspendu"), Rule: "reglage auto_suspendu"} //nolint:misspell // setting name shared with Python
}

// unknownModeRefusal is the refusal of a send mode the matrix does not know, the empty one included.
func unknownModeRefusal(tr *Translator, send, ruleName string) Refusal {
	return Refusal{Code: CodeUnknownMode, Reason: tr.T("regles.mode_inconnu", StringParam("envoi", send)), Rule: ruleName}
}

// proposalRefusals checks the proposal way: a proposal the owner decided, on an approval that counts.
func proposalRefusals(tr *Translator, req SendRequest, ruleName string) []Refusal {
	if !req.Proposal.Present {
		reason := req.Mode.OnOwnerAgreement
		if reason == "" {
			reason = tr.T("regles.proposition_absente")
		}
		return []Refusal{{Code: CodeProposalMissing, Reason: reason, Rule: ruleName}}
	}
	refusals := []Refusal{}
	// The approval is checked apart, so the two refusals are told apart: here it is taken as verified.
	verified := ApprovalEvidence{Present: true, CheckStatus: ApprovalStatusVerified}
	if !ProposalValidated(req.Proposal, verified, req.VerifyMode) {
		detail := tr.T("regles.proposition_non_validee_detail")
		if req.Proposal.State == ProposalStateSent {
			detail = tr.T("regles.proposition_deja_envoyee")
		}
		refusals = append(refusals, Refusal{Code: CodeProposalNotValidated,
			Reason: tr.T("regles.proposition_non_validee", StringParam("detail", detail)), Rule: "proposition"})
	}
	if !ApprovalAccepted(req.Approval, req.VerifyMode) {
		refusals = append(refusals, Refusal{Code: CodeApprovalUnverified, Reason: tr.T("regles.parole_non_verifiee_pont"), Rule: "parole"})
	}
	return refusals
}

// EvaluateSend answers every reason why a message or a mail may not leave; an empty list authorizes it.
//
// The kill switch stops the automatic way only: a proposal the owner validated themselves still goes. An explicit
// never refuses whatever the proposal says.
func EvaluateSend(req SendRequest, tr *Translator) []Refusal {
	// A sealed target is never contacted, whatever the mode, the mandate, or the owner's approval.
	refusals := sealedPersonRefusals(req.TargetSealed, tr)
	ruleName := modeRuleName(tr, req.Mode, "regles.matrice_defaut")
	way := req.Mode.Send
	if way == SendAuto && req.AutoSuspended {
		if ProposalValidated(req.Proposal, req.Approval, req.VerifyMode) {
			way = SendProposal
		} else {
			refusals = append(refusals, suspendedRefusal(tr))
		}
	}
	switch way {
	case SendNever:
		refusals = append(refusals, Refusal{Code: CodeModeNever, Reason: tr.T("regles.mode_jamais"), Rule: ruleName})
	case SendProposal:
		refusals = append(refusals, proposalRefusals(tr, req, ruleName)...)
	case SendAuto:
		refusals = append(refusals, mandateRefusals(tr, req.Mandate, req.VerifyMode, req.Now, "regles.mandat_inactif", ruleName)...)
	default:
		refusals = append(refusals, unknownModeRefusal(tr, req.Mode.Send, ruleName))
	}
	if undecided := undecidedProposalRefusal(tr, req.Proposal); undecided != nil && !hasRefusal(refusals, CodeProposalNotValidated) {
		refusals = append(refusals, *undecided)
	}
	switch req.TargetKind {
	case TargetChat, TargetGroup:
	case TargetMail:
		if !req.MailToOwner {
			refusals = append(refusals, Refusal{Code: CodeMailWithoutOwner, Reason: tr.M("regles.mail_hors_titulaire"), Rule: "mail"})
		}
	default:
		refusals = append(refusals, Refusal{Code: CodeUnsupportedChannel,
			Reason: tr.T("msg.services_envoi.channel_type_unsupported", StringParam("type", req.TargetKind)), Rule: "connecteurs"}) //nolint:misspell // rule name shared with Python
	}
	refusals = append(refusals, memberRefusals(tr, req.Members, req.TargetKind)...)
	if terms := ForbiddenTermsIn(req.Text, req.ForbiddenTerms); len(terms) > 0 {
		refusals = append(refusals, Refusal{Code: CodeForbiddenTerm,
			Reason: tr.T("regles.terme_interdit", StringParam("termes", strings.Join(terms, ", "))), Rule: "canal_garde terme_interdit"}) //nolint:misspell // rule name shared with Python
	}
	if req.UnreadAttachments > 0 {
		refusals = append(refusals, Refusal{Code: CodeAttachmentsUnread,
			Reason: tr.T("regles.pieces_non_lues", IntParam("n", int64(req.UnreadAttachments))), Rule: "piece.lue_le"}) //nolint:misspell // rule name shared with Python
	}
	return refusals
}

// hasRefusal reports whether a list holds a refusal of this code.
func hasRefusal(refusals []Refusal, code string) bool {
	for _, r := range refusals {
		if r.Code == code {
			return true
		}
	}
	return false
}

// undecidedProposalRefusal refuses a send that names a proposal still open, or dropped, whatever the mode: the
// automatic way never jumps over a question put to the owner.
func undecidedProposalRefusal(tr *Translator, proposal ProposalDecision) *Refusal {
	if !proposal.Present {
		return nil
	}
	var state string
	switch proposal.State {
	case ProposalStateOpen:
		state = tr.T("regles.proposition_ouverte")
	case ProposalStateDropped:
		state = tr.T("regles.proposition_abandonnee")
	default:
		return nil
	}
	return &Refusal{Code: CodeProposalNotValidated,
		Reason: tr.T("regles.proposition_non_decidee", StringParam("etat", state)), Rule: "proposition"}
}

// actionTexts are the catalogue keys that differ between a reaction and a calendar write.
type actionTexts struct {
	defaultRule, never, approvalMissing, inactiveMandate string
}

// actionDecisionRefusals checks who decided a reaction or a calendar write: the mandate on the automatic way, the
// approval of the owner otherwise. The kill switch stops the automatic way unless the owner said it themselves.
func actionDecisionRefusals(req ActionRequest, tr *Translator, texts actionTexts) []Refusal {
	refusals := sealedPersonRefusals(req.TargetSealed, tr)
	if req.ApprovalRefusal != nil {
		refusals = append(refusals, *req.ApprovalRefusal)
	}
	ruleName := modeRuleName(tr, req.Mode, texts.defaultRule)
	accepted := ApprovalAccepted(req.Approval, req.VerifyMode)
	way := req.Mode.Send
	if way == SendAuto && req.AutoSuspended {
		if accepted {
			way = SendProposal
		} else {
			refusals = append(refusals, suspendedRefusal(tr))
		}
	}
	switch way {
	case SendNever:
		refusals = append(refusals, Refusal{Code: CodeModeNever, Reason: tr.T(texts.never), Rule: ruleName})
	case SendProposal:
		switch {
		case accepted:
		case req.Approval.Present:
			refusals = append(refusals, Refusal{Code: CodeApprovalUnverified, Reason: tr.T("regles.parole_non_verifiee"), Rule: "parole"})
		case req.ApprovalRefusal == nil:
			refusals = append(refusals, Refusal{Code: CodeApprovalMissing, Reason: tr.T(texts.approvalMissing), Rule: "parole"})
		}
	case SendAuto:
		refusals = append(refusals, mandateRefusals(tr, req.Mandate, req.VerifyMode, req.Now, texts.inactiveMandate, ruleName)...)
	default:
		refusals = append(refusals, unknownModeRefusal(tr, req.Mode.Send, ruleName))
	}
	return refusals
}

// EvaluateReaction answers every reason why a reaction may not be set or removed; an empty list authorizes it.
func EvaluateReaction(req ActionRequest, tr *Translator) []Refusal {
	refusals := actionDecisionRefusals(req, tr, actionTexts{
		defaultRule: "regles.matrice_defaut", never: "regles.mode_jamais",
		approvalMissing: "regles.parole_absente_reaction", inactiveMandate: "regles.mandat_inactif_reaction",
	})
	if req.TargetKind != TargetChat && req.TargetKind != TargetGroup {
		return append(refusals, Refusal{Code: CodeUnsupportedChannel, Reason: tr.T("regles.canal_non_gere"), Rule: "connecteurs"}) //nolint:misspell // rule name shared with Python
	}
	return append(refusals, memberRefusals(tr, req.Members, req.TargetKind)...)
}

// EvaluateCalendarWrite answers every reason why a calendar write may not be done; an empty list authorizes it.
func EvaluateCalendarWrite(req ActionRequest, tr *Translator) []Refusal {
	return actionDecisionRefusals(req, tr, actionTexts{
		defaultRule: "regles.agenda_defaut", never: "regles.mode_jamais_agenda",
		approvalMissing: "regles.parole_absente_agenda", inactiveMandate: "regles.mandat_inactif_agenda",
	})
}

// unexpectedMembers lists who was seen in a group without being expected there, each once, sorted.
func unexpectedMembers(seen, expected []string) []string {
	known := map[string]bool{}
	for _, member := range expected {
		known[foldKey(member)] = true
	}
	extra, listed := []string{}, map[string]bool{}
	for _, member := range seen {
		label := strings.TrimFunc(member, searchSpace)
		if known[foldKey(member)] || listed[label] {
			continue
		}
		listed[label] = true
		extra = append(extra, label)
	}
	sort.Strings(extra)
	return extra
}

// unsafeAddressMark flags an address the source does not guarantee, the same text in every language: it is compared.
const unsafeAddressMark = "(unverified address)"

// memberRefusals checks who reads the message (`_refus_membres`): nobody unexpected in a group, two people at most in
// a one-to-one chat with the expected contact among them. Members that were not read again are a refusal.
func memberRefusals(tr *Translator, ev MemberEvidence, targetKind string) []Refusal {
	refusals := []Refusal{}
	if targetKind != TargetChat && targetKind != TargetGroup {
		return refusals
	}
	notReread := tr.T("regles.membre_non_relu")
	if targetKind == TargetGroup {
		rule := "canal_garde membres_exacts" //nolint:misspell // rule name shared with Python
		if ev.ConfirmedAtPreflight {
			rule = tr.T("regles.regle_membres_preflight")
		}
		switch {
		case ev.ConfirmedAtPreflight && !ev.ExpectedKnown:
			refusals = append(refusals, Refusal{Code: CodeUnconfirmedMembers, Reason: tr.T("regles.membres_non_confirmes"), Rule: rule})
		case !ev.Reread:
			refusals = append(refusals, Refusal{Code: CodeUnexpectedMember, Reason: notReread, Rule: rule})
		default:
			if extra := unexpectedMembers(ev.Seen, ev.Expected); len(extra) > 0 {
				names := strings.Join(extra, ", ")
				reason := tr.T("regles.membre_inattendu", IntParam("n", int64(len(extra))), StringParam("noms", names))
				if strings.Contains(names, unsafeAddressMark) {
					reason += tr.ListSeparator() + tr.T("regles.membre_adresse_non_sure")
				}
				refusals = append(refusals, Refusal{Code: CodeUnexpectedMember, Reason: reason, Rule: rule})
			}
		}
	}
	if !ev.OneToOne && (targetKind != TargetChat || ev.NewConversation) {
		return refusals
	}
	if !ev.Reread {
		if targetKind == TargetChat {
			refusals = append(refusals, Refusal{Code: CodeUnexpectedMember, Reason: notReread, Rule: "membres du chat"}) //nolint:misspell // rule name shared with Python
		}
		return refusals
	}
	if len(ev.Seen) > 2 {
		refusals = append(refusals, Refusal{Code: CodeUnexpectedMember,
			Reason: tr.T("regles.chat_individuel_trop_membres", IntParam("n", int64(len(ev.Seen)))), Rule: "membres du chat"}) //nolint:misspell // rule name shared with Python
	}
	if missing := missingMembers(ev.Seen, ev.Expected); len(missing) > 0 {
		refusals = append(refusals, Refusal{Code: CodeUnexpectedMember,
			Reason: tr.T("regles.membre_absent", StringParam("noms", strings.Join(missing, ", "))), Rule: "canal_membre.attendu"}) //nolint:misspell // rule name shared with Python
	}
	return refusals
}

// missingMembers lists the expected members that were not seen, sorted.
func missingMembers(seen, expected []string) []string {
	present := map[string]bool{}
	for _, member := range seen {
		present[foldKey(member)] = true
	}
	missing := []string{}
	for _, member := range expected {
		if !present[foldKey(member)] {
			missing = append(missing, member)
		}
	}
	sort.Strings(missing)
	return missing
}

// MarkSentence says in one line which signature mark leaves with the text (`phrase_marque`), to read before sending.
func MarkSentence(mark string, markedText *string, mail bool, tr *Translator) string {
	if mail {
		return tr.T("regles.phrase_marque_mail", StringParam("raison", tr.T("regles.raison_marque_mail")))
	}
	if mark != MarkMarquee {
		return tr.T("regles.phrase_marque_ninja")
	}
	text := DefaultMarkText
	if markedText != nil && *markedText != "" {
		text = *markedText
	}
	return tr.T("regles.phrase_marque_marquee", StringParam("marque", text))
}
