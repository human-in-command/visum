// An adapter states the facts; whether a write may have left is decided in the core, and doubt counts as yes.

package core

import (
	"context"
	"errors"
)

const (
	CodeExternal              = "external"
	CodeWriteUncertain        = "write_uncertain" // exit 4: a write may have reached it; never replay it blindly
	CodeConfigInvalid         = "config_invalid"
	CodeUnsupportedCapability = "unsupported_capability"
	CodeAuthRequired          = "auth_required"
	CodeRateLimited           = "rate_limited"

	CodePhoneUnreachable = "phone_unreachable"
	CodePhoneTimeout     = "phone_timeout"
)

func IsPhoneCode(code string) bool {
	return code == CodePhoneUnreachable || code == CodePhoneTimeout
}

// Never a connector failure: the caller reports message_introuvable.
var ErrRemoteAbsent = errors.New("the source holds no such message")

// Recorded by the caller so that a second attempt does not create another one.
type ConnectorLeftover struct {
	ChatRef      string
	DraftRef     string
	DraftDeleted bool
}

// Reason is shown to the owner: it never holds a token, password, query string or body.
type ConnectorError struct {
	Code           string
	Reason         string
	Status         int      // 0 when the call got no answer
	RemoteCode     string   // the code the provider gave, "" when it gave none
	RetryAfter     *float64 // seconds to wait, when the provider said so
	StaleReference bool     // find the item again before another read
	Gaps           []string
	Leftover       ConnectorLeftover
	cause          error
}

// Any cause but a cancellation or deadline is dropped: a transport error can quote a URL, and a URL can carry a secret.
func (e *ConnectorError) WithContextCause(cause error) *ConnectorError {
	for _, kept := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(cause, kept) {
			e.cause = kept
		}
	}
	return e
}

func (e *ConnectorError) Error() string { return e.Reason }

func (e *ConnectorError) Unwrap() error { return e.cause }

func (e *ConnectorError) Block() ErrorBlock {
	return NewErrorBlock(e.code(), e.Reason, e.RetryAfter, nil)
}

func (e *ConnectorError) Exit() int { return ExitCode(e.code()) }

func (e *ConnectorError) code() string {
	if e.Code == "" {
		return CodeExternal
	}
	return e.Code
}

// A failed write may have reached the external system, unless a guardrail refused it or the failure says otherwise.
// A 5xx and an unclassified error are not certain: nobody replays a possible write before checking the source.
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

func IsAuthFailure(err error) bool {
	var failure *ConnectorError
	return errors.As(err, &failure) && PublicCode(failure.code()) == CodeAuthRequired
}

// An empty ability is the default label.
func CapabilityMissingReason(connector, ability string, tr *Translator) string {
	label := tr.T("label.capacite.defaut")
	if ability != "" {
		label = tr.TOr("label.capacite."+ability, label)
	}
	return tr.T("msg.registre.capability_missing",
		StringParam("connector", connector),
		StringParam("capability", label))
}

func CapabilityMissingError(connector, ability string, tr *Translator) error {
	return &ConnectorError{
		Code:   CodeUnsupportedCapability,
		Reason: CapabilityMissingReason(connector, ability, tr),
	}
}

var _ Failure = (*ConnectorError)(nil)
