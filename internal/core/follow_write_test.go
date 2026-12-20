// Pure negative and validation unit tests for `follow set` and `follow remove` guardrails.
// No database, no clock, no server.

package core

import (
	"errors"
	"testing"
)

func TestSelectFollowAxisRefusesZeroOrMultipleAxes(t *testing.T) {
	tr := mustTranslator(t, "en")

	cases := []struct {
		name string
		axes map[string]string
	}{
		{"none", map[string]string{}},
		{"empty_only", map[string]string{"domain": "", "team": ""}},
		{"two_axes", map[string]string{"domain": "example.com", "team": "ops"}},
		{"three_axes", map[string]string{"sender": "3", "topic": "budget", "account": "1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := SelectFollowAxis(tc.axes, tr)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			var appErr *AppError
			if !errors.As(err, &appErr) {
				t.Fatalf("expected *AppError, got %T", err)
			}
			if appErr.Exit() != ExitUsage {
				t.Fatalf("expected exit %d, got %d", ExitUsage, appErr.Exit())
			}
		})
	}

	axis, val, err := SelectFollowAxis(map[string]string{"domain": "  @Example.COM "}, tr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if axis != "domain" || val != "@Example.COM" {
		t.Fatalf("got (%q, %q), want (\"domain\", \"@Example.COM\")", axis, val)
	}
}

func TestValidateFollowTargetValueRefusesInvalidTargets(t *testing.T) {
	tr := mustTranslator(t, "en")

	for _, tc := range []struct {
		axis  string
		value string
	}{
		{"event_change", "bogus"},
		{"event_change", ""},
		{"source_type", "sms"},
		{"source_type", ""},
	} {
		if _, err := ValidateFollowTargetValue(tc.axis, tc.value, tr); err == nil {
			t.Errorf("expected refusal for axis=%q value=%q", tc.axis, tc.value)
		}
	}

	got, err := ValidateFollowTargetValue("domain", "  @@Example.ORG ", tr)
	if err != nil {
		t.Fatalf("unexpected error for domain: %v", err)
	}
	if got != "example.org" {
		t.Fatalf("domain normalized to %q, want %q", got, "example.org")
	}
}

func TestValidateFollowLevelRefusesUnknownLevel(t *testing.T) {
	tr := mustTranslator(t, "en")
	if err := ValidateFollowLevel("bogus", tr); err == nil {
		t.Fatal("expected refusal for unknown level")
	}
	for _, lvl := range FollowLevels {
		if err := ValidateFollowLevel(lvl, tr); err != nil {
			t.Errorf("unexpected error for valid level %q: %v", lvl, err)
		}
	}
}

func TestCanRemoveFollowRuleRefusesMissingAndAlreadyRemoved(t *testing.T) {
	tr := mustTranslator(t, "en")

	errMissing := CanRemoveFollowRule(false, nil, 99, tr)
	if errMissing == nil {
		t.Fatal("expected not_found refusal")
	}
	var appErr *AppError
	if !errors.As(errMissing, &appErr) {
		t.Fatalf("expected *AppError, got %T", errMissing)
	}
	if appErr.Exit() != ExitNotFound || PublicCode(appErr.Code) != "not_found" {
		t.Fatalf("got code=%q exit=%d, want not_found / %d", appErr.Code, appErr.Exit(), ExitNotFound)
	}

	closed := "2026-11-10T10:00:00Z"
	errClosed := CanRemoveFollowRule(true, &closed, 5, tr)
	if errClosed == nil {
		t.Fatal("expected conflict refusal for already removed rule")
	}
	if !errors.As(errClosed, &appErr) {
		t.Fatalf("expected *AppError, got %T", errClosed)
	}
	if appErr.Exit() != ExitConflict || PublicCode(appErr.Code) != "state_conflict" {
		t.Fatalf("got code=%q exit=%d, want state_conflict / %d", appErr.Code, appErr.Exit(), ExitConflict)
	}

	if err := CanRemoveFollowRule(true, nil, 1, tr); err != nil {
		t.Fatalf("expected active rule to be removable, got %v", err)
	}
}
