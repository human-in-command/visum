// The refusal codes of the pre-flight and of the pure write cores (mail, calendar), spelled as the public `error.code`
// of the catalogue (`assistant/locales/errors.json`). They complete guard_codes.go: a refusal is named through one of
// these constants, never by a literal, and a test checks each one against the catalogue, exit code included.

package core

// The codes of a refused pre-flight (exit 3).
const (
	CodePreflightMissing              = "preflight_missing"
	CodePreflightNotConfirmed         = "preflight_not_confirmed"
	CodePreflightAlreadyUsed          = "preflight_already_used"
	CodePreflightActionDifferent      = "preflight_action_different"
	CodePreflightChannelDifferent     = "preflight_channel_different"
	CodePreflightSpaceDifferent       = "preflight_space_different"
	CodePreflightAccountDifferent     = "preflight_account_different"
	CodePreflightEventDifferent       = "preflight_event_different"
	CodePreflightMessageDifferent     = "preflight_message_different"
	CodePreflightRecipientsDifferent  = "preflight_recipients_different"
	CodePreflightTextDifferent        = "preflight_text_different"
	CodePreflightMembersDifferent     = "preflight_members_different"
	CodePreflightNotMail              = "preflight_not_mail"
	CodePreflightSubjectDifferent     = "preflight_subject_different"
	CodePreflightAttachmentsDifferent = "preflight_attachments_different"
	CodePreflightMailDifferent        = "preflight_mail_different"
	CodePreflightBlockingAlert        = "preflight_blocking_alert"
	CodeCommitmentWithoutMandate      = "commitment_without_mandate"
	CodeUndeclaredCommitment          = "undeclared_commitment"
)

// codeBlockingAlertSubcoded is the base of the code each blocking alert is refused under in the list of refusals: Python
// spells it by its internal name there, `code:alert`, and the error itself by the public code.
const codeBlockingAlertSubcoded = "preflight_alerte_bloquante" //nolint:misspell // internal name shared with Python

// The codes of a stale pre-flight or of a conversation that moved (exit 6): read again and redo. CodeConversationMoved
// keeps its original name: a published code is never renamed.
const (
	CodePreflightExpired       = "preflight_expired"
	CodeConversationMoved      = "discussion_a_bouge"
	CodeConversationNotReread  = "conversation_not_reread"
	CodeOwnerWroteConversation = "owner_wrote"
)

// The codes of a refused mail (exit 3).
const (
	CodeAutoMailForbidden           = "auto_mail_forbidden"
	CodeRecipientForbidden          = "recipient_forbidden"
	CodeRecipientMissing            = "recipient_missing"
	CodeInvalidRecipients           = "invalid_recipients"
	CodeBlindCopy                   = "blind_copy"
	CodeAttachmentForbidden         = "attachment_forbidden"
	CodeInlineImageRefused          = "inline_image_refused"
	CodeProposalNotAnEmail          = "proposal_not_an_email"
	CodeProposalForOtherMessage     = "proposal_for_other_message"
	CodeProposalEmailDifferent      = "proposal_email_different"
	CodeMailChannelMissing          = "mail_channel_missing"
	CodeDraftMode                   = "draft_mode"
	CodeManualMark                  = "manual_mark"
	CodeMailUncertain               = "mail_uncertain"
	CodeUnreadableSourceAttachments = "unreadable_source_attachments"
)

// CodeCannotCreateChat is the code of a conversation that cannot be opened for these recipients (exit 3).
const CodeCannotCreateChat = "cannot_create_chat"

// The codes of a refused calendar write (exit 3), one for each blocking alert of its pre-flight, plus missing
// calendar channel and uncertain pending write.
const (
	CodeAgendaEventCancelled   = "agenda_evenement_annule"
	CodeAgendaOwnerOrganizes   = "agenda_titulaire_organisateur"
	CodeAgendaEventIsBlock     = "agenda_evenement_bloc"
	CodeAgendaNotABlock        = "agenda_pas_un_bloc"
	CodeAgendaDecisionOpposite = "agenda_decision_contraire"
	CodeCalendarChannelMissing = "calendar_channel_missing"
	CodeAgendaUncertain        = "agenda_uncertain"
)

// DistinctRefusals puts lists of refusals together, each refusal once: the same code for the same reason is told once, in
// the order of its first appearance. Two codes, or two reasons, are two refusals.
func DistinctRefusals(lists ...[]Refusal) []Refusal {
	seen := map[[2]string]bool{}
	out := []Refusal{}
	for _, list := range lists {
		for _, r := range list {
			key := [2]string{PublicCode(r.Code), r.Reason}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, r)
		}
	}
	return out
}
