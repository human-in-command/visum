// Optional automatic-mode attachment blocking (#675): pure configuration helpers, the approval
// rule for disabling the guard, and guardrail evaluation (`auto_attachment_blocked`).

package core

import "strings"

// SettingAutoBlockAttachments is the global boolean setting blocking attachments on automatic sends.
const SettingAutoBlockAttachments = "auto_block_attachments"

// ParseAutoBlockAttachmentsValue reads a stored `reglage` boolean value: absent, blank, false, or
// invalid reads as false (off by default).
func ParseAutoBlockAttachmentsValue(raw string, present bool) bool {
	if !present {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes", "on":
		return true
	default:
		return false
	}
}

// BlockAttachmentsChangeRequiresApproval reports whether changing `auto_block_attachments` from
// oldBlocked to newBlocked relaxes the guard and therefore requires the owner's approval: turning
// it on (or keeping it unchanged) is free; turning it off while active (`true -> false`) requires
// owner approval.
func BlockAttachmentsChangeRequiresApproval(oldBlocked, newBlocked bool) bool {
	return oldBlocked && !newBlocked
}

// EvaluateAutoBlockAttachments refuses an automatic send (not covered by a validated proposal or
// owner approval) carrying any attachment or inline file when `auto_block_attachments` is enabled.
func EvaluateAutoBlockAttachments(blocked, automatic, hasAttachments bool, tr *Translator) []Refusal {
	if !blocked || !automatic || !hasAttachments {
		return nil
	}
	reason := "regles.auto_attachment_blocked" //nolint:misspell // locale key shared with reglage
	if tr != nil {
		reason = tr.T(reason)
	}
	return []Refusal{{
		Code:   CodeAutoAttachmentBlocked,
		Reason: reason,
		Rule:   "reglage " + SettingAutoBlockAttachments, //nolint:misspell // setting name shared with reglage
	}}
}
