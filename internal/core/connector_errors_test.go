package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestWriteMayHaveLeftCountsDoubtAsYes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"no error", nil, false},
		{"a guardrail refusal", NewRefusals(Refusal{Code: CodePreflightMissing}), false},
		{"a certain failure", &ConnectorError{Code: CodeExternal, Status: 400}, false},
		{"a failure without a code", &ConnectorError{}, false},
		{"rate limiting", &ConnectorError{Code: CodeRateLimited, Status: 429}, false},
		{"an uncertain write", &ConnectorError{Code: CodeWriteUncertain}, true},
		{"its internal name", &ConnectorError{Code: "ecriture_incertaine"}, true},
		{"a 5xx told as certain", &ConnectorError{Code: CodeExternal, Status: 502}, true},
		{"a wrapped uncertain write", fmt.Errorf("send: %w", &ConnectorError{Code: CodeWriteUncertain}), true},
		{"an error nobody classified", errors.New("boom"), true},
		{"a canceled context", context.Canceled, true},
	}
	for _, c := range cases {
		if got := WriteMayHaveLeft(c.err); got != c.want {
			t.Errorf("%s: got %t, want %t", c.name, got, c.want)
		}
	}
}

func TestConnectorErrorKeepsTheContextCauseAlone(t *testing.T) {
	const secret = "token-in-a-transport-error"
	failure := (&ConnectorError{Reason: "network error"}).WithContextCause(errors.New(secret))
	if failure.Unwrap() != nil {
		t.Error("the cause of a transport error is kept")
	}
	canceled := (&ConnectorError{Reason: "network error"}).WithContextCause(fmt.Errorf("%s: %w", secret, context.Canceled))
	if !errors.Is(canceled, context.Canceled) {
		t.Error("the cancellation is lost")
	}
	if strings.Contains(fmt.Sprintf("%+v %#v", canceled, canceled.Unwrap()), secret) {
		t.Error("the text of the cause is kept")
	}
}

func TestConnectorErrorCodesExitAsTheCatalogueSays(t *testing.T) {
	for code, exit := range map[string]int{
		"": ExitExternal, CodeExternal: ExitExternal, CodeWriteUncertain: ExitExternal, CodeConfigInvalid: ExitUsage,
		CodeAuthRequired: ExitAuth, CodeRateLimited: ExitRateLimit,
	} {
		failure := &ConnectorError{Code: code}
		if failure.Exit() != exit {
			t.Errorf("%q exits %d, want %d", code, failure.Exit(), exit)
		}
		if _, known := Lookup(failure.Block().Code); !known {
			t.Errorf("%q is not in the catalogue", code)
		}
	}
}
