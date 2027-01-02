// A write is certain not to have left when the provider refused it (3xx, 4xx) or no connection was made; otherwise it is uncertain, and is never resent.
// No reason quotes the transport's error text: it may hold an address and its secrets, so it names its kind.

package connectors

import (
	"context"
	"crypto/tls"
	"errors"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const (
	kindCanceled    = "canceled"
	kindTimeout     = "timeout"
	kindName        = "name resolution failed"
	kindCertificate = "certificate refused"
	kindRefused     = "connection failed"
	kindInterrupted = "connection interrupted"
)

type exchange struct {
	target string
	write  bool
	tr     *core.Translator
}

func (x exchange) param() core.Param { return core.StringParam("cible", x.target) }

func networkKind(ctx context.Context, err error) (kind string, neverConnected bool) {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errStalled):
		return kindTimeout, false
	case errors.Is(cause, context.DeadlineExceeded):
		return kindTimeout, false
	case cause != nil:
		return kindCanceled, false
	}
	var name *net.DNSError
	if errors.As(err, &name) {
		return kindName, true
	}
	var certificate *tls.CertificateVerificationError
	if errors.As(err, &certificate) {
		return kindCertificate, true
	}
	var operation *net.OpError
	if errors.As(err, &operation) && (operation.Op == "dial" || operation.Op == "proxyconnect") {
		if operation.Timeout() {
			return kindTimeout, true
		}
		return kindRefused, true
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return kindTimeout, false
	}
	return kindInterrupted, false
}

func networkDetail(kind string) string {
	switch kind {
	case kindCertificate:
		return "certificate refused"
	case kindCanceled:
		return "canceled"
	case kindInterrupted:
		return "connection interrupted"
	default:
		return "could not be reached"
	}
}

// connected says a connection had been made: whatever the error, a write may then have left.
func (x exchange) networkFailure(ctx context.Context, err error, connected bool) *core.ConnectorError {
	kind, neverConnected := networkKind(ctx, err)
	failure := &core.ConnectorError{Code: core.CodeExternal, Detail: networkDetail(kind),
		Reason: x.tr.T("msg.rest.network_error", x.param(), core.StringParam("erreur", kind))}
	if x.write && (connected || !neverConnected) {
		failure.Code = core.CodeWriteUncertain
		failure.Reason = x.tr.T("msg.rest.write_uncertain_network", x.param(), core.StringParam("erreur", kind))
	}
	return failure.WithContextCause(context.Cause(ctx))
}

func (x exchange) statusFailure(status int, header http.Header, now func() time.Time) *core.ConnectorError {
	if status >= 200 && status < 300 {
		return nil
	}
	code := core.IntParam("statut", int64(status))
	failure := &core.ConnectorError{Code: core.CodeExternal, Status: status,
		Reason: x.tr.T("msg.rest.http_error", code, x.param())}
	switch {
	case status == http.StatusUnauthorized:
		failure.Code = core.CodeAuthRequired
	case status == http.StatusTooManyRequests:
		failure.Code = core.CodeRateLimited
		failure.RetryAfter = ParseRetryAfter(header, now)
	case status >= 300 && status < 400:
		failure.Reason = x.tr.T("msg.rest.redirect_refused", code, x.param())
	case x.write && (status >= 500 || status < 200):
		failure.Code = core.CodeWriteUncertain
		failure.Reason = x.tr.T("msg.rest.write_uncertain_http", code, x.param())
	}
	return failure
}

// A 2xx that cannot be read: the write was received, and nothing proves how it ended.
func (x exchange) unreadable(status int) *core.ConnectorError {
	code := core.IntParam("statut", int64(status))
	if x.write {
		return &core.ConnectorError{Code: core.CodeWriteUncertain, Status: status, Detail: "unreadable answer",
			Reason: x.tr.T("msg.rest.write_reply_unreadable", code, x.param())}
	}
	return &core.ConnectorError{Code: core.CodeExternal, Status: status, Detail: "unreadable answer",
		Reason: x.tr.T("msg.rest.reply_unreadable", code, x.param())}
}

func (x exchange) tooLarge(status int, limit int64) *core.ConnectorError {
	if x.write {
		return x.unreadable(status)
	}
	return &core.ConnectorError{Code: core.CodeExternal, Status: status, Detail: "answer too large",
		Reason: x.tr.T("msg.rest.response_too_large", core.IntParam("max", limit))}
}

// Retry-After is a number of seconds or a date; nil when absent or makes no sense.
func ParseRetryAfter(header http.Header, now func() time.Time) *float64 {
	text := strings.TrimSpace(header.Get("Retry-After"))
	if text == "" {
		return nil
	}
	seconds, err := strconv.ParseFloat(text, 64)
	if err != nil {
		if now == nil {
			now = time.Now
		}
		until, dateErr := http.ParseTime(text)
		if dateErr != nil {
			return nil
		}
		seconds = math.Ceil(max(0, until.Sub(now()).Seconds()))
	}
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		return nil
	}
	return &seconds
}
