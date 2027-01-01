// Spelled as the public error.code of the catalogue: a guardrail names its refusal through one of these, never by a literal.

package core

const (
	CodeAutoSuspended             = "auto_suspended"
	CodeAutoSendCapReached        = "auto_send_cap_reached"
	CodeAutoAttachmentBlocked     = "auto_attachment_blocked"
	CodeModeNever                 = "mode_never"
	CodeUnknownMode               = "unknown_mode"
	CodeProposalMissing           = "proposal_missing"
	CodeProposalNotValidated      = "proposal_not_validated"
	CodeApprovalMissing           = "approval_missing"
	CodeApprovalUnverified        = "approval_unverified"
	CodeInactiveMandate           = "inactive_mandate"
	CodeMandateWithoutApproval    = "mandate_without_approval"
	CodeMandateApprovalUnverified = "mandate_approval_unverified"
	CodeMailWithoutOwner          = "mail_without_owner"
	CodeUnconfirmedMembers        = "unconfirmed_members"
	CodeUnexpectedMember          = "unexpected_member"
	CodeForbiddenTerm             = "forbidden_term"
	CodeAttachmentsUnread         = "attachments_unread"
	CodeUnsupportedChannel        = "unsupported_channel"
	CodeContentBlocked            = "content_blocked"
	CodeQualificationRequired     = "qualification_required"
	CodeReactionWithoutSourceID   = "message_without_remote_id"
	CodeReactionUncertain         = "reaction_uncertain"
	CodePersonSealed              = "person_sealed"
)
