// The owner's agreement on one send (ported from `ecarts_accord`, `ecarts_accord_parole` and the agreement alerts of
// `assistant/noyau/preflight.py`): without a mandate, a text that commits the owner leaves only when the owner agreed to
// these exact words, for these recipients, with nothing added. Pure: the stored proposal, answer and approval in, what
// is missing out.

package core

import (
	"slices"
	"strings"
)

// The mail operations, as stored.
const (
	MailForward = "transferer" //nolint:misspell // stored operation shared with Python
	MailReply   = "repondre"
	MailCreate  = "creer"
)

// MailOperations are the three mail operations.
var MailOperations = []string{MailForward, MailReply, MailCreate}

// What an agreement may lack, as Python names it: the approval itself, the text, the recipients, something added that
// the proposal does not show, the members of a group nobody confirmed.
const (
	AgreementGapApproval   = "accord"
	AgreementGapText       = "texte"
	AgreementGapRecipients = "destinataires"
	AgreementGapAdditions  = "ajouts"
	AgreementGapMembers    = "membres"

	agreementGapWord = "parole"
)

// OwnerAgreement is whether the owner agreed to one very send. Checked says the agreement was looked for: the zero
// value is no agreement. Gaps is what is missing from it.
type OwnerAgreement struct {
	Checked bool
	Gaps    []string
}

// Covers reports whether the agreement was looked for and lacks nothing.
func (a OwnerAgreement) Covers() bool { return a.Checked && len(a.Gaps) == 0 }

// mailWithoutProposal reports whether a mail operation never goes through a proposal: a proposal answers a mail.
func mailWithoutProposal(operation string) bool {
	return operation == MailCreate || operation == MailForward
}

// AgreedProposal is a stored proposal as an agreement reads it. Recipients are the names shown to the owner, separated
// by commas.
type AgreedProposal struct {
	State      string
	Text       string
	Recipients string
}

// OwnerAnswer is the stored answer of the owner to a proposal. FinalText is the corrected text, "" when they kept it.
type OwnerAnswer struct {
	Answer    string
	FinalText string
}

// AgreementCheck is one send and the proposal it rests on. Recipients are today's names, separated by commas, unless
// RecipientsBoundElsewhere says the pre-flight binds them. Additions says something leaves that the proposal does not
// show. MembersBound says a guard or the confirmed pre-flight holds the members of the group.
type AgreementCheck struct {
	Proposal                 *AgreedProposal
	Answer                   *OwnerAnswer
	Approval                 ApprovalEvidence
	VerifyMode               string
	Text                     string
	Recipients               string
	RecipientsBoundElsewhere bool
	Additions                bool
	MembersBound             bool
}

// agreementNames is a list of names separated by commas, as a sorted list without blanks.
func agreementNames(names string) []string {
	out := []string{}
	for _, name := range strings.Split(names, ",") {
		if name = strings.TrimFunc(name, searchSpace); name != "" {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// CheckAgreement is what the owner's agreement lacks to cover this very send (`ecarts_accord`).
func CheckAgreement(check AgreementCheck) OwnerAgreement {
	missing := OwnerAgreement{Checked: true, Gaps: []string{AgreementGapApproval}}
	if check.Proposal == nil || check.Answer == nil {
		return missing
	}
	if check.Answer.Answer != AnswerValidatedAsIs && check.Answer.Answer != AnswerCorrected {
		return missing
	}
	decision := ProposalDecision{Present: true, State: check.Proposal.State, Answer: &check.Answer.Answer}
	if !ProposalValidated(decision, check.Approval, check.VerifyMode) {
		return missing
	}
	gaps := []string{}
	agreed := check.Answer.FinalText
	if agreed == "" {
		agreed = check.Proposal.Text
	}
	if SealedText(agreed) != SealedText(check.Text) {
		gaps = append(gaps, AgreementGapText)
	}
	if !check.RecipientsBoundElsewhere && !slices.Equal(agreementNames(check.Proposal.Recipients), agreementNames(check.Recipients)) {
		gaps = append(gaps, AgreementGapRecipients)
	}
	if check.Additions {
		gaps = append(gaps, AgreementGapAdditions)
	}
	if !check.MembersBound {
		gaps = append(gaps, AgreementGapMembers)
	}
	return OwnerAgreement{Checked: true, Gaps: gaps}
}

// CheckMailApproval is the owner's agreement on a mail that has no proposal, a new mail or a forward
// (`ecarts_accord_parole`): the approval alone, since the confirmed pre-flight binds the text and the recipients.
func CheckMailApproval(approval ApprovalEvidence, verifyMode string) OwnerAgreement {
	if ApprovalAccepted(approval, verifyMode) {
		return OwnerAgreement{Checked: true}
	}
	return OwnerAgreement{Checked: true, Gaps: []string{AgreementGapApproval}}
}

// MayAwaitAgreement says whether a text that commits may be prepared without a mandate, waiting for the owner to agree
// to it word for word (`engagement_sur_accord`): a message or a mail, never in the mode never, never for a reaction or the
// calendar.
func MayAwaitAgreement(action, send, mailOperation string) bool {
	if send == SendNever {
		return false
	}
	return action == PreflightActionMessage || (action == PreflightActionMail && slices.Contains(MailOperations, mailOperation))
}

// CommitmentReminder is the commitment rule, as a pre-flight recalls it (`rappel_engagement`).
func CommitmentReminder(tr *Translator) string { return tr.T("msg.preflight.commitment_reminder") }

// DeclaredMail is a mail as its pre-flight declares it. MessageID is the mail it answers or forwards, nil for a new
// one. BeyondProposal says a reply does not go to its sender alone, or carries files.
type DeclaredMail struct {
	Operation      string
	MessageID      *int64
	BeyondProposal bool
}

// AgreementAlert is the alert of a pre-flight that commits the owner and waits for their agreement (`alerte_accord`).
// A nil mail is a message.
func AgreementAlert(mail *DeclaredMail, tr *Translator) PreflightAlert {
	alert := PreflightAlert{Code: alertCodeEngagementAccordRequis, Severity: AlertAttention}
	if mail != nil && mailWithoutProposal(mail.Operation) {
		alert.Text = tr.M("preflight.alerte_engagement_mail_seul",
			StringParam("operation", tr.Name(CategoryCommands, mail.Operation)))
		return alert
	}
	alert.Text = tr.M("preflight.alerte_engagement_accord")
	if mail != nil && mail.BeyondProposal && mail.MessageID != nil {
		alert.Text += " " + tr.M("preflight.alerte_engagement_reponse", IntParam("message", *mail.MessageID)) //nolint:misspell // name shared with Python
	}
	return alert
}

// AwaitedAgreement is what the pre-flight said of the owner's agreement it waits for, "" when it waits for none.
func AwaitedAgreement(alerts []PreflightAlert) string {
	for _, alert := range alerts {
		if alert.Code == alertCodeEngagementAccordRequis {
			return alert.Text
		}
	}
	return ""
}
