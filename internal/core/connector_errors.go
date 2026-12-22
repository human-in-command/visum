// The failure of a connector, as every adapter reports it (ported from the error classes of
// `assistant/connecteurs/base.py`). The type is part of the port: the store and the rules read it without knowing which
// provider failed. An adapter states the facts; whether a write may have left is decided here, and doubt counts as yes.

package core

import (
	"context"
	"errors"
)

// The codes of a failed connector call, spelled as the public `error.code` of the catalogue.
const (
	CodeExternal              = "external"               // exit 4: the external system failed, for certain
	CodeWriteUncertain        = "write_uncertain"        // exit 4: a write may have reached it, never replay it blindly
	CodeConfigInvalid         = "config_invalid"         // exit 2
	CodeUnsupportedCapability = "unsupported_capability" // exit 3: the connector does not support this ability
	CodeAuthRequired          = "auth_required"          // exit 7
	CodeRateLimited           = "rate_limited"           // exit 8

	// The paired phone of a bridge (Google Messages) does not answer: the bridge says so, and the failure keeps its own
	// code rather than the generic external one. Exit 4.
	CodePhoneUnreachable = "phone_unreachable"
	CodePhoneTimeout     = "phone_timeout"
)

// IsPhoneCode says that a public code names a paired phone that does not answer.
func IsPhoneCode(code string) bool {
	return code == CodePhoneUnreachable || code == CodePhoneTimeout
}

// ErrRemoteAbsent says the source holds no such message (`lire_mail` answering None in the reference): the caller
// reports it as `message_introuvable`, exit 5, and never as a connector failure.
var ErrRemoteAbsent = errors.New("the source holds no such message")

// ConnectorLeftover is what a failed write left at the source although no message left: a conversation that was opened,
// a draft that was created. The caller records it, so that a second attempt does not create another one.
type ConnectorLeftover struct {
	ChatRef      string
	DraftRef     string
	DraftDeleted bool
}

// ConnectorError is one failed call to an external system. Reason is shown to the owner: it never holds a token, a
// password, a query string or a body. RemoteCode is the code of the provider, not to be confused with Code.
type ConnectorError struct {
	Code           string
	Reason         string
	Status         int      // the HTTP status, 0 when the call got no answer
	RemoteCode     string   // the code the provider gave, "" when it gave none
	RetryAfter     *float64 // seconds to wait, when the provider said so
	StaleReference bool     // the reference names nothing any more: find the item again before another read
	Gaps           []string // how what was read again differs from what was declared
	Leftover       ConnectorLeftover
	cause          error
}

// WithContextCause keeps the cancellation or the deadline that ended a call, so that errors.Is finds it. Any other
// cause is dropped: the text of a transport error can quote a URL, and a URL can carry a secret.
func (e *ConnectorError) WithContextCause(cause error) *ConnectorError {
	for _, kept := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(cause, kept) {
			e.cause = kept
		}
	}
	return e
}

func (e *ConnectorError) Error() string { return e.Reason }

// Unwrap is context.Canceled, context.DeadlineExceeded or nil.
func (e *ConnectorError) Unwrap() error { return e.cause }

// Block is the `error` object of the envelope of this failure.
func (e *ConnectorError) Block() ErrorBlock {
	return NewErrorBlock(e.code(), e.Reason, e.RetryAfter, nil)
}

// Exit is the exit code of the CLI for this failure.
func (e *ConnectorError) Exit() int { return ExitCode(e.code()) }

func (e *ConnectorError) code() string {
	if e.Code == "" {
		return CodeExternal
	}
	return e.Code
}

// WriteMayHaveLeft reports whether a failed write may have reached the external system: its reservation is then kept,
// and nobody replays it before checking at the source. Only a refusal of a guardrail and a connector failure that says
// otherwise are certain. A 5xx, and an error nobody classified, are not.
func WriteMayHaveLeft(err error) bool {
	if err == nil {
		return false
	}
	var failure *ConnectorError
	if errors.As(err, &failure) {
		return PublicCode(failure.code()) == CodeWriteUncertain || failure.Status >= 500
	}
	var refusal *RefusalsError
	return !errors.As(err, &refusal)
}

// IsAuthFailure reports whether a connector failure says the sign-in is dead or lacks the consent.
func IsAuthFailure(err error) bool {
	var failure *ConnectorError
	return errors.As(err, &failure) && PublicCode(failure.code()) == CodeAuthRequired
}

// CapabilityMissingReason formats the reason text when a connector does not support an ability.
// ability is a `label.capacite.<key>` suffix or empty for the default label.
func CapabilityMissingReason(connector, ability string, tr *Translator) string {
	label := tr.T("label.capacite.defaut")
	if ability != "" {
		label = tr.TOr("label.capacite."+ability, label)
	}
	return tr.T("msg.registre.capability_missing",
		StringParam("connector", connector),
		StringParam("capability", label))
}

// CapabilityMissingError builds the non-retryable guardrail error for a connector lacking ability.
func CapabilityMissingError(connector, ability string, tr *Translator) error {
	return &ConnectorError{
		Code:   CodeUnsupportedCapability,
		Reason: CapabilityMissingReason(connector, ability, tr),
	}
}

var _ Failure = (*ConnectorError)(nil)
