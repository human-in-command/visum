// Every doubt ends in a refusal, never in an approval.

package core

import (
	"errors"
	"strconv"
	"strings"
)

const CodeApprovalUnverifiable = "approval_unverifiable"

const codeBridgeFailed = "pont_echec" //nolint:misspell // catalogue internal code

func bridgeMessageText(msg Value, key string) (string, bool) {
	value, present := msg.Object.Get(key)
	if !present || value.Kind != ValueString {
		return "", false
	}
	return value.Text, true
}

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

// The channel is `channel`, or `thread_id` when that one is null or absent.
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

// Bridge words are not shown to a key with a reach: they could tell a missing message from another (#909).
func IsBridgeFailure(err error) bool {
	var failure *AppError
	return errors.As(err, &failure) && failure.Code == codeBridgeFailed
}

// Nil for any other failure, configuration errors included: it is answered as it stands.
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

// Nil when verified.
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

// Outside the owner's thread only the author is verified; false inside it.
func OutsideOwnerThreadWarning(thread int64, ownerThread string, tr *Translator) (string, bool) {
	cited := strconv.FormatInt(thread, 10)
	if cited == ownerThread {
		return "", false
	}
	return tr.T("warn.parole.hors_fil", StringParam("fil", cited), StringParam("fil_titulaire", ownerThread)), true
}

// Quoted back in refusals; both spellings read back alike.
func BridgeReferenceText(thread, message int64, tr *Translator) string {
	return tr.T("msg.paroles.thread_ref",
		StringParam("fil", strconv.FormatInt(thread, 10)), StringParam("msg", strconv.FormatInt(message, 10))) //nolint:misspell // catalogue parameters shared with Python
}
