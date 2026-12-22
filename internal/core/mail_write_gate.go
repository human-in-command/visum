// The gate of an outgoing mail (ported from `controler_mail`, `verifier_proposition` and `refus_parole_mail` of
// `assistant/noyau/mail.py`): a mail leaves on the owner's word only, a decided proposal or an accepted approval, and is
// the mail they decided. No mandate ever sends one on its own. Pure: the facts in, every refusal that applies out, and
// an empty list is the only authorization. The zero value of a request refuses.

package core

import (
	"regexp"
	"slices"
	"strings"
)

// MailSendRequest is one mail about to leave. ApprovalRefusals are the refusals met while reading the approval that was
// given: they are told instead of its absence. Blocklist is the patterns of the setting. BlindCopySupported says the
// connector sets a blind copy and reads it back.
type MailSendRequest struct {
	Operation          string
	Mode               SendMode
	AutoSuspended      bool
	Proposal           ProposalDecision
	Approval           ApprovalEvidence
	ApprovalRefusals   []Refusal
	VerifyMode         string
	Recipients         MailRecipients
	Blocklist          []string
	UnreadAttachments  int
	BlindCopySupported bool
	SealedRecipients   []string // recipients who are sealed: refuse person_sealed regardless of mandates
}

// EvaluateMailSend answers every reason why a mail may not leave (`controler_mail`), each once.
func EvaluateMailSend(req MailSendRequest, tr *Translator) []Refusal {
	rule := modeRuleName(tr, req.Mode, "regles.matrice_defaut")
	// A sealed recipient is never contacted, whatever the mode, the mandate, or the owner's approval.
	refusals := sealedMailRefusals(req.Recipients, req.SealedRecipients, tr)
	if !slices.Contains(MailOperations, req.Operation) {
		refusals = append(refusals, invalidRecipients(tr, tr.T("msg.mail.unknown_operation", StringParam("operation", PythonRepr(req.Operation)))))
	}
	switch req.Mode.Send {
	case SendNever:
		refusals = append(refusals, Refusal{Code: CodeModeNever, Reason: tr.T("mail.mode_jamais"), Rule: rule})
	case SendProposal, SendAuto:
	default:
		refusals = append(refusals, unknownModeRefusal(tr, req.Mode.Send, rule))
	}
	refusals = append(refusals, mailDecisionRefusals(req, rule, tr)...)
	refusals = append(refusals, mailRecipientRefusals(req, tr)...)
	if req.Operation == MailForward && req.UnreadAttachments != 0 {
		refusals = append(refusals, Refusal{Code: CodeAttachmentsUnread, Rule: tr.T("rule_label.attachment_read_at"),
			Reason: tr.T("mail.pieces_non_lues", IntParam("n", int64(req.UnreadAttachments)))})
	}
	return DistinctRefusals(refusals)
}

// mailDecisionRefusals checks that the owner decided this mail: a proposal they agreed to, or their approval alone.
func mailDecisionRefusals(req MailSendRequest, rule string, tr *Translator) []Refusal {
	refusals := []Refusal{}
	approved := ApprovalAccepted(req.Approval, req.VerifyMode)
	decided := ProposalValidated(req.Proposal, req.Approval, req.VerifyMode)
	sent := req.Proposal.Present && req.Proposal.State == ProposalStateSent
	unverified := func(key string) Refusal {
		return Refusal{Code: CodeApprovalUnverified, Reason: tr.T(key), Rule: tr.T("rule_label.approval")}
	}
	notValidated := func(reason string) Refusal {
		return Refusal{Code: CodeProposalNotValidated, Reason: reason, Rule: tr.T("rule_label.proposal")}
	}
	if !decided && (req.Proposal.Present || !approved) {
		if req.Mode.Send == SendAuto {
			refusals = append(refusals, Refusal{Code: CodeAutoMailForbidden, Reason: tr.T("mail.auto_interdit"), Rule: "mail"})
			if req.AutoSuspended {
				refusals = append(refusals, suspendedRefusal(tr))
			}
		}
		switch {
		case req.Proposal.Present:
			detail := "regles.proposition_non_validee_detail"
			if sent {
				detail = "regles.proposition_deja_envoyee"
			}
			refusals = append(refusals, notValidated(tr.T("regles.proposition_non_validee", StringParam("detail", tr.T(detail)))))
		case !req.Approval.Present && len(req.ApprovalRefusals) == 0:
			refusals = append(refusals, Refusal{Code: CodeProposalMissing, Reason: tr.T("mail.proposition_absente"), Rule: rule})
		}
		switch {
		case req.Approval.Present && !approved:
			refusals = append(refusals, unverified("mail.parole_non_verifiee"))
		case req.Proposal.Present && !req.Approval.Present:
			refusals = append(refusals, unverified("mail.parole_validation_non_verifiee"))
		}
	}
	if sent {
		refusals = append(refusals, notValidated(tr.T("mail.proposition_deja_envoyee")))
	}
	return append(refusals, req.ApprovalRefusals...)
}

// invalidRecipients is the refusal of recipients that do not read.
func invalidRecipients(tr *Translator, reason string) Refusal {
	return Refusal{Code: CodeInvalidRecipients, Reason: reason, Rule: tr.T("msg.services_mail.rule_explicit_recipients")}
}

// mailRecipientRefusals checks who the mail is written to: readable addresses, none on the blocklist, one primary
// recipient at least, and a blind copy only where the connector sets it.
func mailRecipientRefusals(req MailSendRequest, tr *Translator) []Refusal {
	refusals := []Refusal{}
	for _, list := range [][]string{req.Recipients.To, req.Recipients.Cc, req.Recipients.Bcc} {
		if _, unreadable, ok := writeAddresses(list); !ok {
			refusals = append(refusals, invalidRecipients(tr,
				tr.T("msg.mail.unreadable_address", StringParam("adresse", PythonRepr(unreadable)))))
		}
	}
	refusals = append(refusals, BlocklistRefusals(req.Recipients, req.Blocklist, tr)...)
	if len(req.Recipients.To) == 0 {
		refusals = append(refusals, preflightRefusal(CodeRecipientMissing, tr.T("mail.destinataire_absent")))
	}
	if len(req.Recipients.Bcc) > 0 && !req.BlindCopySupported {
		refusals = append(refusals, Refusal{Code: CodeBlindCopy, Reason: tr.T("mail.copie_cachee"), Rule: tr.T("rule_label.recipients")})
	}
	return refusals
}

// replyToSenderOnly reports whether a reply goes to the sender of the original mail and to nobody else: what a proposal
// shows (`a_l_expediteur_seul`).
func replyToSenderOnly(original OriginalMail, recipients MailRecipients, owner []string, tr *Translator) bool {
	expected := ResolveMailRecipients(MailDraftRecipients{Operation: MailReply, Original: &original, Owner: owner}, tr)
	return len(expected.Errors) == 0 && len(CompareMailRecipients(expected.MailRecipients, recipients)) == 0
}

// DecidedProposal is the proposal a mail rests on. MessageID is the mail it answers, ChannelType the type of its
// channel, Text the words the owner decided.
type DecidedProposal struct {
	ID          int64
	MessageID   *int64
	ChannelType string
	Text        string
}

// MailAgainstProposal is one mail and the proposal it rests on. Original is the mail it answers, nil for a new one.
// ExtraApproval says an accepted approval comes with the proposal: on a reply it covers what the proposal does not show,
// never another text nor another message.
type MailAgainstProposal struct {
	Proposal      DecidedProposal
	Mail          MailContent
	Text          string
	Original      *OriginalMail
	Owner         []string
	ExtraApproval bool
}

// ProposalMailRefusals refuses a mail that is not the one of the decided proposal (`verifier_proposition`). A proposal
// holds a reply: an original mail, its sender, a text. Everything else asks for the owner's word on that very mail.
func ProposalMailRefusals(check MailAgainstProposal, tr *Translator) []Refusal {
	proposal, rule := check.Proposal, tr.T("rule_label.proposal")
	if proposal.ChannelType != ChannelMail || proposal.MessageID == nil {
		return []Refusal{{Code: CodeProposalNotAnEmail, RuleFirst: true, Rule: rule, Reason: tr.T("mail.proposition_pas_mail", IntParam("id", proposal.ID))}}
	}
	if check.Original != nil && *proposal.MessageID != check.Original.ID {
		return []Refusal{{Code: CodeProposalForOtherMessage, RuleFirst: true, Rule: rule, Reason: tr.T("msg.services_mail.proposal_other_message",
			IntParam("proposition", proposal.ID), IntParam("message", *proposal.MessageID), IntParam("attendu", check.Original.ID))}}
	}
	gaps := []string{}
	gap := func(name string) { gaps = append(gaps, tr.T("mail.proposition_ecart_"+name)) }
	otherText := SealedText(check.Text) != SealedText(proposal.Text)
	if otherText {
		gap("texte")
	}
	reply := check.Mail.Operation == MailReply && check.Original != nil
	covered := check.ExtraApproval && reply
	if !reply {
		gap("operation")
	} else if !covered {
		if !replyToSenderOnly(*check.Original, check.Mail.Recipients, check.Owner, tr) {
			gap("destinataires")
		}
		if check.Mail.Subject != FinalMailSubject(MailReply, "", check.Original.Subject) {
			gap("objet")
		}
	}
	if len(check.Mail.Files) > 0 && !covered {
		gap("pieces")
	}
	if len(gaps) == 0 {
		return []Refusal{}
	}
	way := "mail.proposition_voie_reponse" //nolint:misspell // message key shared with Python
	if !reply {
		way = "mail.proposition_voie_autre"
	} else if otherText {
		way = "mail.proposition_voie_texte"
	}
	message := Param{Key: "message"}
	if check.Original != nil {
		message.Value = check.Original.ID
	}
	id := IntParam("id", proposal.ID)
	return []Refusal{{Code: CodeProposalEmailDifferent, RuleFirst: true, Rule: rule, Reason: tr.T("mail.proposition_differente", id, //nolint:misspell // name shared with Python
		StringParam("ecarts", strings.Join(gaps, tr.ListSeparator())), StringParam("voie", tr.M(way, id, message)))}}
}

// approvalSourceNotes is the source of an approval said in the notes chat of the owner, as stored.
const approvalSourceNotes = "notes"

// MailApproval is an approval given for a mail: where it was said, the thread of the owner, and whether another mail
// already left on it. A thread nobody knows is nil.
type MailApproval struct {
	Source      string
	Thread      *int64
	OwnerThread *int64
	AlreadyUsed bool
}

// MailApprovalRefusals refuses an approval that cannot cover a mail (`refus_parole_mail`): said outside the thread of
// the owner, or already used. A declared one has no thread, nor has one said in the notes chat.
func MailApprovalRefusals(approval MailApproval, tr *Translator) []Refusal {
	refusals, rule := []Refusal{}, tr.T("rule_label.approval")
	inThread := approval.Thread != nil && approval.OwnerThread != nil && *approval.Thread == *approval.OwnerThread
	if approval.Source != approvalSourceNotes && approval.Source != ApprovalSourceDeclared && !inThread {
		refusals = append(refusals, Refusal{Code: CodeApprovalOutsideThread, RuleFirst: true, Rule: rule, Reason: tr.T("mail.parole_hors_fil",
			optionalIDParam("fil", approval.Thread), optionalIDParam("attendu", approval.OwnerThread))})
	}
	if approval.AlreadyUsed {
		refusals = append(refusals, Refusal{Code: CodeApprovalAlreadyUsed, RuleFirst: true, Rule: rule, Reason: tr.T("mail.parole_deja_utilisee")})
	}
	return refusals
}

// The prefixes a subject already carries: the one of a reply, the one of a forward.
var (
	replySubjectPattern   = regexp.MustCompile(`(?i)^(?:re|r\x{e9}f|r\x{e9}p)[` + guardSpaceSet + `]*:`)
	forwardSubjectPattern = regexp.MustCompile(`(?i)^(?:tr|fw|fwd)[` + guardSpaceSet + `]*:`)
)

// FinalMailSubject is the subject of a mail (`objet_final`): the one given, else the one of the original with its
// prefix. A new mail must give one: "" is no subject.
func FinalMailSubject(operation, given, original string) string {
	if subject := strings.TrimFunc(given, searchSpace); subject != "" {
		return subject
	}
	original = strings.TrimFunc(original, searchSpace)
	switch operation {
	case MailReply:
		if replySubjectPattern.MatchString(original) {
			return original
		}
		return "Re: " + original
	case MailForward:
		if forwardSubjectPattern.MatchString(original) {
			return original
		}
		return "TR: " + original
	default:
		return ""
	}
}
