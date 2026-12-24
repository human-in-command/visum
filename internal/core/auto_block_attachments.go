package core

import "strings"

const SettingAutoBlockAttachments = "auto_block_attachments"

// Absent, blank or invalid reads as off, by default.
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

// Only turning this guard off (true -> false) needs the owner's approval; turning it on or keeping it is free.
func BlockAttachmentsChangeRequiresApproval(oldBlocked, newBlocked bool) bool {
	return oldBlocked && !newBlocked
}

// Refuses an automatic send with an attachment or inline file, unless a validated proposal or owner approval covers it.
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
		Rule:   tr.T("rule_label.setting_auto_block_attachments"),
	}}
}
