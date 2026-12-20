// Pure negative and positive unit tests of the style validation and refusal guardrails (issue
// #446): state conflicts, correction merging and rejections, and the owner-approval guardrail. No
// database is opened here.
package core

import (
	"errors"
	"strings"
	"testing"
)

func proposedStyleLine() StyleLine {
	opening := "Hi there"
	notes := "Original note"
	return StyleLine{
		ID:          7,
		AddressForm: "tu",
		Register:    "cordial",
		Length:      "courte",
		Emojis:      "rare",
		Opening:     &opening,
		Notes:       &notes,
		Examples:    []string{"old example"},
		Trust:       "faible",
		Status:      StyleStatusProposed,
	}
}

func TestCheckStyleValidatable(t *testing.T) {
	tr := mustTranslator(t, "en")
	if err := CheckStyleValidatable(proposedStyleLine(), tr); err != nil {
		t.Fatalf("open proposed line should be validatable: %v", err)
	}
	cases := []struct {
		name       string
		status     string
		validTo    string
		wantClosed bool
	}{
		{"already validated", StyleStatusValidated, "", false},
		{"already refused", StyleStatusRefused, "", false},
		{"closed proposal", StyleStatusProposed, "2026-10-20T10:00:00Z", true},
		{"closed refused", StyleStatusRefused, "2026-10-20T10:00:00Z", true},
	}
	for _, tc := range cases {
		line := proposedStyleLine()
		line.Status = tc.status
		line.ValidTo = tc.validTo
		err := CheckStyleValidatable(line, tr)
		var app *AppError
		if !errors.As(err, &app) || app.Code != codeStateConflict || ExitCode(app.Code) != ExitConflict {
			t.Fatalf("%s: expected state_conflict (exit 6), got %v", tc.name, err)
		}
		hasClosed := strings.Contains(app.Reason, "closed")
		if hasClosed != tc.wantClosed {
			t.Fatalf("%s: closed suffix = %v, want %v (reason: %q)", tc.name, hasClosed, tc.wantClosed, app.Reason)
		}
	}
}

func TestCheckStyleRefusable(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, status := range []string{StyleStatusProposed, StyleStatusValidated} {
		line := proposedStyleLine()
		line.Status = status
		if err := CheckStyleRefusable(line, tr); err != nil {
			t.Fatalf("open %s line should be refusable: %v", status, err)
		}
	}
	for _, tc := range []struct {
		name    string
		status  string
		validTo string
	}{
		{"already refused", StyleStatusRefused, ""},
		{"closed proposal", StyleStatusProposed, "2026-10-20T10:00:00Z"},
		{"closed validated", StyleStatusValidated, "2026-10-20T10:00:00Z"},
	} {
		line := proposedStyleLine()
		line.Status = tc.status
		line.ValidTo = tc.validTo
		err := CheckStyleRefusable(line, tr)
		var app *AppError
		if !errors.As(err, &app) || app.Code != codeStateConflict || ExitCode(app.Code) != ExitConflict {
			t.Fatalf("%s: expected state_conflict (exit 6), got %v", tc.name, err)
		}
	}
}

func TestStyleApplyCorrections(t *testing.T) {
	tr := mustTranslator(t, "en")
	line := proposedStyleLine()

	has, _, err := StyleApplyCorrections(line, nil, tr)
	if err != nil || has {
		t.Fatalf("no corrections: got has=%v err=%v", has, err)
	}

	has, vals, err := StyleApplyCorrections(line, []string{"tutoiement=vous", "notes=  Updated note  "}, tr)
	if err != nil || !has {
		t.Fatalf("valid corrections failed: has=%v err=%v", has, err)
	}
	if vals.AddressForm != "vous" || vals.Trust != StyleTrustHigh {
		t.Fatalf("unexpected corrected values: %+v", vals)
	}
	if vals.Notes == nil || *vals.Notes != "Updated note" {
		t.Fatalf("expected trimmed note, got %v", vals.Notes)
	}
	if vals.Examples != nil {
		t.Fatalf("stale examples must be dropped when examples are not corrected, got %v", *vals.Examples)
	}

	_, withTrust, err := StyleApplyCorrections(line, []string{"confiance=moyenne", "exemples=One|Two"}, tr)
	if err != nil {
		t.Fatalf("explicit trust and examples failed: %v", err)
	}
	if withTrust.Trust != "moyenne" || withTrust.Examples == nil || !strings.Contains(*withTrust.Examples, "Two") {
		t.Fatalf("unexpected trust/examples: %+v", withTrust)
	}
}

func TestStyleApplyCorrectionsRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	line := proposedStyleLine()
	for _, tc := range []struct {
		name  string
		items []string
	}{
		{"missing equals", []string{"tutoiement"}},
		{"unknown field", []string{"color=blue"}},
		{"bad json examples", []string{"exemples=[broken"}},
		{"invalid enum value", []string{"tutoiement=shouty"}},
		{"blank example", []string{"exemples=[\"   \"]"}},
		{"opening too long", []string{"ouverture=" + strings.Repeat("x", 121)}},
	} {
		_, _, err := StyleApplyCorrections(line, tc.items, tr)
		var app *AppError
		if !errors.As(err, &app) || app.Code != "usage" || ExitCode(app.Code) != ExitUsage {
			t.Fatalf("%s: expected usage error (exit 2), got %v", tc.name, err)
		}
	}

	minimal := StyleLine{ID: 8, AddressForm: "tu", Register: StyleUnknown, Length: StyleUnknown, Emojis: StyleUnknown, Status: StyleStatusProposed}
	_, _, err := StyleApplyCorrections(minimal, []string{"tutoiement=inconnu"}, tr)
	var app *AppError
	if !errors.As(err, &app) || app.Code != "usage" {
		t.Fatalf("clearing last informative field must fail with usage, got %v", err)
	}
}

func TestRequireStyleApprovalID(t *testing.T) {
	tr := mustTranslator(t, "en")
	if err := RequireStyleApprovalID(12, tr); err != nil {
		t.Fatalf("positive approval id should pass: %v", err)
	}
	for _, bad := range []int64{0, -1} {
		err := RequireStyleApprovalID(bad, tr)
		var ref *RefusalsError
		if !errors.As(err, &ref) || len(ref.Refusals) != 1 {
			t.Fatalf("approval id %d: expected RefusalsError, got %v", bad, err)
		}
		if ref.Refusals[0].Code != CodeApprovalMissing || ExitCode(ref.Refusals[0].Code) != ExitGuardrail {
			t.Fatalf("approval id %d: expected %s (exit 3), got %+v", bad, CodeApprovalMissing, ref.Refusals[0])
		}
	}
}
