// Zero-leak structured logger for the Google Messages bridge.
//
// Only fixed technical metadata (event name, HTTP method, route pattern, status, duration, integer counts,
// and catalog error codes) may be logged. Message bodies, contacts, phone numbers, conversation titles,
// conversation or message IDs, cookies, auth tokens, and decryption keys are never accepted or printed.
package bridge

import (
	"io"
	"log/slog"
	"os"
)

// SafeLogger emits JSON log lines strictly limited to non-sensitive technical fields.
type SafeLogger struct {
	log *slog.Logger
}

// NewSafeLogger creates a structured JSON logger writing to w (defaults to os.Stderr when w is nil).
func NewSafeLogger(w io.Writer) *SafeLogger {
	if w == nil {
		w = os.Stderr
	}
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo})
	return &SafeLogger{log: slog.New(h)}
}

// Event logs a technical lifecycle event with optional safe code.
func (l *SafeLogger) Event(event, code string) {
	if l == nil || l.log == nil {
		return
	}
	if code == "" {
		l.log.Info(event)
		return
	}
	l.log.Info(event, slog.String("code", code))
}

// Listen logs the validated loopback bind address at startup.
func (l *SafeLogger) Listen(addr string, readOnly bool) {
	if l == nil || l.log == nil {
		return
	}
	l.log.Info("bridge_listen", slog.String("listen", addr), slog.Bool("read_only", readOnly))
}

// HTTPRequest logs one handled HTTP request using only the static route pattern (never raw paths, queries, or headers).
func (l *SafeLogger) HTTPRequest(method, routePattern string, status int, durationMS int64, errorCode string) {
	if l == nil || l.log == nil {
		return
	}
	attrs := []any{
		slog.String("method", method),
		slog.String("route", routePattern),
		slog.Int("status", status),
		slog.Int64("duration_ms", durationMS),
	}
	if errorCode != "" {
		attrs = append(attrs, slog.String("error_code", errorCode))
	}
	l.log.Info("http_request", attrs...)
}
