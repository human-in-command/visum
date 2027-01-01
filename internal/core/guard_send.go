// An empty list of refusals is the only authorization. The zero value of a request refuses: a forgotten field reads as "not proven".
// Where Python lets a missing value pass (no current instant, an unknown kind of target, a refused approval), this file refuses.

package core

import (
	"cmp"
	"sort"
	"strings"
)

// The kinds of target of a send, shared with the Python module byte for byte.
const (
	TargetChat  = "chat"
	TargetGroup = "canal_groupe" //nolint:misspell // stored target kind shared with Python
	TargetMail  = "mail"
)

const (
	ProposalStateOpen      = "ouverte"    //nolint:misspell // stored state shared with Python
	ProposalStateDecided   = "decidee"    //nolint:misspell // stored state shared with Python
	ProposalStateValidated = "validee"    //nolint:misspell // stored state shared with Python
	ProposalStateSent      = "envoyee"    //nolint:misspell // stored state shared with Python
	ProposalStateDropped   = "abandonnee" //nolint:misspell // stored state shared with Python
)

// The mandate a resolved mode names; its end is "" when it has none.
type MandateEvidence struct {
	State          string
	ExpiresAt      string
	ApprovalID     *int64
	ApprovalStatus string
	ApprovalSource string
}

// Reread: without the members read again at the source, Seen proves nothing; OneToOne checks a one-to-one chat with a guard.
// A TargetChat with no guard is checked as one-to-one, unless NewConversation opens it (nobody to read again yet).
// ConfirmedAtPreflight: a group with no exact-members guard expects the members a pre-flight confirmed (ExpectedKnown: that exists).
type MemberEvidence struct {
	OneToOne             bool
	NewConversation      bool
	Reread               bool
	Seen                 []string
	ConfirmedAtPreflight bool
	ExpectedKnown        bool
	Expected             []string
}

type SendRequest struct {
	Mode              SendMode
	AutoSuspended     bool
	TargetKind        string
	TargetSealed      bool // the target is sealed: refuse person_sealed regardless of mandates
	Proposal          ProposalDecision
	Approval          ApprovalEvidence
	Mandate           *MandateEvidence
	VerifyMode        string // `[approval] verify`: only "none" accepts a declared approval
	Now               string // UTC ISO
	MailToOwner       bool
	Members           MemberEvidence
	ForbiddenTerms    []string
	Text              string
	UnreadAttachments int
}

// ApprovalRefusal stands in place of a missing approval, so a refused approval never reads as an authorization.
type ActionRequest struct {
	Mode            SendMode
	AutoSuspended   bool
	Approval        ApprovalEvidence
	ApprovalRefusal *Refusal
	Mandate         *MandateEvidence
	VerifyMode      string
	Now             string
	TargetKind      string
	TargetSealed    bool // the target is sealed: refuse person_sealed regardless of mandates
	Members         MemberEvidence
	PreflightRef    string
}

func modeRuleName(tr *Translator, mode SendMode, defaultKey string) string {
	if id := mode.ShownRuleID(); id != nil && *id != 0 {
		return tr.T("rule_label.mode_rule", IntParam("id", *id))
	}
	if mode.HiddenRule {
		return tr.T("msg.services_preflight.hidden_rule")
	}
	return tr.T(defaultKey)
}

// An end that is reached, unreadable, or cannot be compared with the current instant counts as reached.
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

func mandateRefusals(tr *Translator, m *MandateEvidence, verifyMode, nowISO, inactiveKey, ruleName string) []Refusal {
	refusals := []Refusal{}
	if !mandateStands(m, nowISO) {
		refusals = append(refusals, Refusal{Code: CodeInactiveMandate, Reason: tr.T(inactiveKey), Rule: ruleName})
	}
	switch {
	case m == nil || m.ApprovalID == nil || *m.ApprovalID == 0:
		refusals = append(refusals, Refusal{Code: CodeMandateWithoutApproval, Reason: tr.T("regles.mandat_sans_parole"), Rule: tr.T("rule_label.mandate")})
	case !MandateApprovalAccepted(m.ApprovalStatus, m.ApprovalSource, verifyMode):
		refusals = append(refusals, Refusal{Code: CodeMandateApprovalUnverified, Reason: tr.T("regles.mandat_parole_non_verifiee"), Rule: tr.T("rule_label.mandate")})
	}
	return refusals
}

func suspendedRefusal(tr *Translator) Refusal {
	return Refusal{Code: CodeAutoSuspended, Reason: tr.T("regles.auto_suspendu"), Rule: tr.T("rule_label.setting_auto_suspended")}
}

// unknownModeRefusal is the refusal of a send mode the matrix does not know, the empty one included.
func unknownModeRefusal(tr *Translator, send, ruleName string) Refusal {
	return Refusal{Code: CodeUnknownMode, Reason: tr.T("regles.mode_inconnu", StringParam("envoi", send)), Rule: ruleName}
}

func proposalRefusals(tr *Translator, req SendRequest, ruleName string) []Refusal {
	if !req.Proposal.Present {
		reason := req.Mode.OnOwnerAgreement
		if reason == "" {
			reason = tr.T("regles.proposition_absente")
		}
		return []Refusal{{Code: CodeProposalMissing, Reason: reason, Rule: ruleName}}
	}
	refusals := []Refusal{}
	// Checked apart, so the two refusals are told apart: here the approval is taken as verified.
	verified := ApprovalEvidence{Present: true, CheckStatus: ApprovalStatusVerified}
	if !ProposalValidated(req.Proposal, verified, req.VerifyMode) {
		detail := tr.T("regles.proposition_non_validee_detail")
		if req.Proposal.State == ProposalStateSent {
			detail = tr.T("regles.proposition_deja_envoyee")
		}
		refusals = append(refusals, Refusal{Code: CodeProposalNotValidated,
			Reason: tr.T("regles.proposition_non_validee", StringParam("detail", detail)), Rule: tr.T("rule_label.proposal")})
	}
	if !ApprovalAccepted(req.Approval, req.VerifyMode) {
		refusals = append(refusals, Refusal{Code: CodeApprovalUnverified, Reason: tr.T("regles.parole_non_verifiee_pont"), Rule: tr.T("rule_label.approval")})
	}
	return refusals
}

// The kill switch stops the automatic way only: a proposal the owner validated themselves still goes.
// An explicit never refuses whatever the proposal says.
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
			Reason: tr.T("msg.services_envoi.channel_type_unsupported", StringParam("type", req.TargetKind)), Rule: tr.T("rule_label.connectors")})
	}
	refusals = append(refusals, memberRefusals(tr, req.Members, req.TargetKind)...)
	if terms := ForbiddenTermsIn(req.Text, req.ForbiddenTerms); len(terms) > 0 {
		refusals = append(refusals, Refusal{Code: CodeForbiddenTerm,
			Reason: tr.T("regles.terme_interdit", StringParam("termes", strings.Join(terms, ", "))), Rule: tr.T("rule_label.guarded_channel_forbidden_term")})
	}
	if req.UnreadAttachments > 0 {
		refusals = append(refusals, Refusal{Code: CodeAttachmentsUnread,
			Reason: tr.T("regles.pieces_non_lues", IntParam("n", int64(req.UnreadAttachments))), Rule: tr.T("rule_label.attachment_read_at")})
	}
	return refusals
}

func hasRefusal(refusals []Refusal, code string) bool {
	for _, r := range refusals {
		if r.Code == code {
			return true
		}
	}
	return false
}

// Refuses a send naming a proposal still open or dropped, whatever the mode: the automatic way never jumps over a question put to the owner.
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
		Reason: tr.T("regles.proposition_non_decidee", StringParam("etat", tr.Value(state))), Rule: tr.T("rule_label.proposal")}
}

type actionTexts struct {
	defaultRule, never, approvalMissing, inactiveMandate, approvalMissingFix string
}

// The kill switch stops the automatic way unless the owner said it themselves.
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
			refusals = append(refusals, Refusal{Code: CodeApprovalUnverified, Reason: tr.T("regles.parole_non_verifiee"), Rule: tr.T("rule_label.approval")})
		case req.ApprovalRefusal == nil:
			ref := StringParam("ref", cmp.Or(req.PreflightRef, DefaultPreflightRef))
			missing := Refusal{Code: CodeApprovalMissing, Reason: tr.T(texts.approvalMissing, ref), Rule: tr.T("rule_label.approval")}
			if texts.approvalMissingFix != "" {
				fix := tr.T(texts.approvalMissingFix, ref)
				missing.Fix = &fix
			}
			refusals = append(refusals, missing)
		}
	case SendAuto:
		refusals = append(refusals, mandateRefusals(tr, req.Mandate, req.VerifyMode, req.Now, texts.inactiveMandate, ruleName)...)
	default:
		refusals = append(refusals, unknownModeRefusal(tr, req.Mode.Send, ruleName))
	}
	return refusals
}

func EvaluateReaction(req ActionRequest, tr *Translator) []Refusal {
	refusals := actionDecisionRefusals(req, tr, actionTexts{
		defaultRule: "regles.matrice_defaut", never: "regles.mode_jamais",
		approvalMissing: "regles.parole_absente_reaction", inactiveMandate: "regles.mandat_inactif_reaction",
	})
	if req.TargetKind != TargetChat && req.TargetKind != TargetGroup {
		return append(refusals, Refusal{Code: CodeUnsupportedChannel, Reason: tr.T("regles.canal_non_gere"), Rule: tr.T("rule_label.connectors")})
	}
	return append(refusals, memberRefusals(tr, req.Members, req.TargetKind)...)
}

func EvaluateCalendarWrite(req ActionRequest, tr *Translator) []Refusal {
	return actionDecisionRefusals(req, tr, actionTexts{
		defaultRule: "regles.agenda_defaut", never: "regles.mode_jamais_agenda",
		approvalMissing: "regles.parole_absente_agenda", inactiveMandate: "regles.mandat_inactif_agenda",
		approvalMissingFix: "regles.parole_absente_agenda_fix",
	})
}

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

// Flags an address the source does not guarantee; compared by its exact text, so it stays the same in every language.
const unsafeAddressMark = "(unverified address)"

func memberRefusals(tr *Translator, ev MemberEvidence, targetKind string) []Refusal {
	refusals := []Refusal{}
	if targetKind != TargetChat && targetKind != TargetGroup {
		return refusals
	}
	notReread := tr.T("regles.membre_non_relu")
	if targetKind == TargetGroup {
		rule := tr.T("rule_label.guarded_channel_exact_members")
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
			refusals = append(refusals, Refusal{Code: CodeUnexpectedMember, Reason: notReread, Rule: tr.T("rule_label.chat_members")})
		}
		return refusals
	}
	if len(ev.Seen) > 2 {
		refusals = append(refusals, Refusal{Code: CodeUnexpectedMember,
			Reason: tr.T("regles.chat_individuel_trop_membres", IntParam("n", int64(len(ev.Seen)))), Rule: tr.T("rule_label.chat_members")}) //nolint:misspell // catalogue key shared with Python
	}
	if missing := missingMembers(ev.Seen, ev.Expected); len(missing) > 0 {
		refusals = append(refusals, Refusal{Code: CodeUnexpectedMember,
			Reason: tr.T("regles.membre_absent", StringParam("noms", strings.Join(missing, ", "))), Rule: tr.T("rule_label.channel_member_expected")})
	}
	return refusals
}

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
