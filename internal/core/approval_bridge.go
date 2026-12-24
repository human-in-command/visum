// The bridge step of the owner's approval (ported from `controler` and `_ligne_verifiee` of `assistant/paroles.py`):
// how the message the control bridge gave back is read, which refusal answers a bridge that refuses the reading or an
// approval that does not count, and when an approval cited outside the owner's thread is only warned about. Pure: the
// bridge call and the database are the caller's; every doubt ends in a refusal, never in an approval.

package core

import (
	"errors"
	"strconv"
	"strings"
)

// CodeApprovalUnverifiable is the public code of a bridge that refused to read the cited approval.
const CodeApprovalUnverifiable = "approval_unverifiable"

// codeBridgeFailed is the internal code of a failure of the control bridge.
const codeBridgeFailed = "pont_echec" //nolint:misspell // catalogue internal code

// bridgeMessageText reads one field of a bridge message as Python does when it takes a text: a string as it is,
// nothing for anything else.
func bridgeMessageText(msg Value, key string) (string, bool) {
	value, present := msg.Object.Get(key)
	if !present || value.Kind != ValueString {
		return "", false
	}
	return value.Text, true
}

// bridgeIdentifier renders a thread or channel the way `str()` does: its text or its number; false when absent.
func bridgeIdentifier(msg Value, key string) (string, bool) {
	value, present := msg.Object.Get(key)
	if !present {
		return "", false
	}
	switch value.Kind {
	case ValueString:
		return value.Text, true
	case ValueInt:
		return strconv.FormatInt(value.Int, 10), true
	case ValueFloat:
		return PythonRepr(value.Float), true
	case ValueBool:
		if value.Bool {
			return "True", true
		}
		return "False", true
	case ValueNull, ValueList, ValueObject:
		return "", false
	default:
		return "", false
	}
}

// bridgeAuthor is the handle of a bridge message author: the `handle` of an object, or the text of a plain string.
func bridgeAuthor(msg Value) string {
	author, present := msg.Object.Get("author")
	if !present {
		return ""
	}
	switch author.Kind {
	case ValueString:
		return author.Text
	case ValueObject:
		handle, _ := bridgeMessageText(author, "handle")
		return handle
	case ValueNull, ValueBool, ValueInt, ValueFloat, ValueList:
		return ""
	default:
		return ""
	}
}

// BridgeApprovalMessage reads the message object the bridge answered into the form the check takes. The channel is
// `channel`, or `thread_id` when that one is null or absent, as `verifier_parole` reads it.
func BridgeApprovalMessage(msg Value) *BridgeMessage {
	if msg.Kind != ValueObject {
		return nil
	}
	out := &BridgeMessage{Author: bridgeAuthor(msg)}
	if present, ok := msg.Object.Get("channel"); ok && present.Kind != ValueNull {
		if channel, found := bridgeIdentifier(msg, "channel"); found {
			out.Channel = &channel
		}
	} else if thread, found := bridgeIdentifier(msg, "thread_id"); found {
		out.ThreadID = &thread
	}
	out.Text, _ = bridgeMessageText(msg, "text")
	out.Content, _ = bridgeMessageText(msg, "content")
	out.Body, _ = bridgeMessageText(msg, "body")
	out.CreatedAt, _ = bridgeMessageText(msg, "created_at")
	if reply, ok := bridgeIdentifier(msg, "reply_to"); ok {
		out.ReplyTo, _ = strconv.ParseInt(reply, 10, 64)
	}
	return out
}

// IsBridgeFailure says err is a failure of the bridge itself, whose text is the bridge's own words: a key with a reach
// is told the one refusal instead, since those words could tell a missing message from another one (#909).
func IsBridgeFailure(err error) bool {
	var failure *AppError
	return errors.As(err, &failure) && failure.Code == codeBridgeFailed
}

// BridgeReadRefusal answers the refusal of a bridge that denies reading the thread (`controler`): an external
// failure whose text says « refus » or « denied » is a refusal of the guardrail family. Nil when the failure is any
// other (a configuration error included): it is answered as it stands.
func BridgeReadRefusal(err error, thread int64, tr *Translator) *RefusalsError {
	var failure *AppError
	if !errors.As(err, &failure) || failure.Code != codeBridgeFailed {
		return nil
	}
	text := failure.Reason
	lower := strings.ToLower(text)
	if !strings.Contains(lower, "refus") && !strings.Contains(lower, "denied") {
		return nil
	}
	detail := searchRunesPrefix(pythonStrip(text), 200)
	return NewRefusals(Refusal{Code: CodeApprovalUnverifiable,
		Reason: tr.T("refus.parole.pont_refus", StringParam("fil", strconv.FormatInt(thread, 10)),
			StringParam("detail", detail)),
		Rule: tr.T("regle.parole_titulaire")})
}

// BridgeApprovalRefusal is the refusal of a bridge approval whose check is not verified (`refus_pour`); nil when
// it is verified. A wrong author is answered in the mode of the check: the remedy cites a thread reference.
func BridgeApprovalRefusal(check ApprovalCheck, thread, message int64, expectedAuthor string, tr *Translator) error {
	code, reason, refused := ApprovalStatusRefusal(check.Status, check.Author, expectedAuthor, tr)
	if !refused {
		return nil
	}
	var fix *string
	if code == CodeWrongAuthor {
		remedy := WrongAuthorFix(true, tr)
		fix = &remedy
	}
	return NewRefusals(Refusal{Code: code, Fix: fix, Reason: reason, Rule: tr.T("msg.paroles.rule_label",
		StringParam("fil", strconv.FormatInt(thread, 10)), StringParam("msg", strconv.FormatInt(message, 10)))})
}

// OutsideOwnerThreadWarning is the warning of an approval cited in a thread other than the owner's: only its author
// is verified. False when it is the owner's thread.
func OutsideOwnerThreadWarning(thread int64, ownerThread string, tr *Translator) (string, bool) {
	cited := strconv.FormatInt(thread, 10)
	if cited == ownerThread {
		return "", false
	}
	return tr.T("warn.parole.hors_fil", StringParam("fil", cited), StringParam("fil_titulaire", ownerThread)), true
}

// BridgeReferenceText is the reference `approval verify` builds from its two numbers, a thread and a message, in
// the language in force: the reference may be quoted back in a refusal, and both spellings read back alike.
func BridgeReferenceText(thread, message int64, tr *Translator) string {
	return tr.T("msg.paroles.thread_ref",
		StringParam("fil", strconv.FormatInt(thread, 10)), StringParam("msg", strconv.FormatInt(message, 10))) //nolint:misspell // catalogue parameters shared with Python
}
