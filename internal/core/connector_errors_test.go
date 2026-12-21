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
		{"unsupported capability", &ConnectorError{Code: CodeUnsupportedCapability}, false},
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
		CodeUnsupportedCapability: ExitGuardrail, CodeAuthRequired: ExitAuth, CodeRateLimited: ExitRateLimit,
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

func TestCapabilityMissingError(t *testing.T) {
	en, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	fr, err := NewTranslator(LangFrench)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		connector  string
		ability    string
		tr         *Translator
		wantReason string
	}{
		{
			name:       "named ability in english",
			connector:  "m365",
			ability:    "chercher_mails",
			tr:         en,
			wantReason: "connector “m365” does not support mail search",
		},
		{
			name:       "empty ability falls back to default",
			connector:  "whatsapp",
			ability:    "",
			tr:         en,
			wantReason: "connector “whatsapp” does not support this operation",
		},
		{
			name:       "unknown ability falls back to default",
			connector:  "demo",
			ability:    "unknown_ability",
			tr:         en,
			wantReason: "connector “demo” does not support this operation",
		},
		{
			name:       "nil translator defaults to english",
			connector:  "demo",
			ability:    "valider_reaction",
			tr:         nil,
			wantReason: "connector “demo” does not support reactions",
		},
		{
			name:       "french reason text",
			connector:  "whatsapp",
			ability:    "valider_reaction",
			tr:         fr,
			wantReason: "le connecteur « whatsapp » ne sait pas faire : les réactions",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := CapabilityMissingError(tc.connector, tc.ability, tc.tr)
			var ce *ConnectorError
			if !errors.As(got, &ce) {
				t.Fatalf("expected *ConnectorError, got %T", got)
			}
			if ce.Code != CodeUnsupportedCapability || ce.Exit() != ExitGuardrail {
				t.Fatalf("code=%q exit=%d, want %q exit %d", ce.Code, ce.Exit(), CodeUnsupportedCapability, ExitGuardrail)
			}
			block := ce.Block()
			if block.Code != "unsupported_capability" || block.Family != "guardrail" || block.Fix == nil || *block.Fix == "" {
				t.Fatalf("unexpected block: %+v", block)
			}
			if ce.Reason != tc.wantReason {
				t.Fatalf("reason=%q, want %q", ce.Reason, tc.wantReason)
			}
			if WriteMayHaveLeft(got) {
				t.Fatal("unsupported capability must never be treated as uncertain write")
			}
		})
	}
}
