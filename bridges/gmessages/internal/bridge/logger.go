// Zero-leak: only fixed technical metadata is logged, never bodies, contacts, phone numbers, IDs, cookies, tokens or keys.
package bridge

import (
	"io"
	"log/slog"
	"os"
)

type SafeLogger struct {
	log *slog.Logger
}

func NewSafeLogger(w io.Writer) *SafeLogger {
	if w == nil {
		w = os.Stderr
	}
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo})
	return &SafeLogger{log: slog.New(h)}
}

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

func (l *SafeLogger) Listen(addr string, readOnly bool) {
	if l == nil || l.log == nil {
		return
	}
	l.log.Info("bridge_listen", slog.String("listen", addr), slog.Bool("read_only", readOnly))
}

// Logs the route pattern only: never raw paths, queries or headers.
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
