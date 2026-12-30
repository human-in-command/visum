package router

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestRunRealDoesNotWaitForDescendantHoldingPipes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	previous := routerWaitDelay
	routerWaitDelay = 100 * time.Millisecond
	t.Cleanup(func() { routerWaitDelay = previous })

	cases := []struct {
		name    string
		script  string
		timeout time.Duration
		reason  string
	}{
		{"timeout", "sleep 5 & wait", 100 * time.Millisecond, "timed out after"},
		{"parent exits first", "sleep 5 &", 3 * time.Second, "WaitDelay expired"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			_, err := runReal(context.Background(), []string{"sh", "-c", tc.script}, tc.timeout)
			if elapsed := time.Since(start); elapsed >= 2*time.Second {
				t.Fatalf("runReal blocked for %s", elapsed)
			}
			var appErr *core.AppError
			if !errors.As(err, &appErr) || appErr.Code != codeExternal || !strings.Contains(appErr.Reason, tc.reason) {
				t.Fatalf("error = %v, want %s containing %q", err, codeExternal, tc.reason)
			}
		})
	}
}
