// Refusals are named through these constants, never by a literal: a test checks each one against the error catalogue, exit code included.

package core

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

// In the list of refusals each blocking alert is `code:alert` under this internal name; the error carries the public code.
const codeBlockingAlertSubcoded = "preflight_alerte_bloquante" //nolint:misspell // internal name shared with Python

// CodeConversationMoved keeps its original name: a published code is never renamed.
const (
	CodePreflightExpired       = "preflight_expired"
	CodeConversationMoved      = "discussion_a_bouge"
	CodeConversationNotReread  = "conversation_not_reread"
	CodeOwnerWroteConversation = "owner_wrote"
)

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

const CodeCannotCreateChat = "cannot_create_chat"

const (
	CodeAgendaEventCancelled   = "agenda_evenement_annule"
	CodeAgendaOwnerOrganizes   = "agenda_titulaire_organisateur"
	CodeAgendaEventIsBlock     = "agenda_evenement_bloc"
	CodeAgendaNotABlock        = "agenda_pas_un_bloc"
	CodeAgendaDecisionOpposite = "agenda_decision_contraire"
	CodeCalendarChannelMissing = "calendar_channel_missing"
	CodeAgendaUncertain        = "agenda_uncertain"
)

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
