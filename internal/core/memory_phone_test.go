// Pure unit tests of E.164 normalization (ported from the table cases of
// tests/test_telephone.py): international and national forms, refusals, and the configured
// country code rules. Synthetic numbers only.
package core

import (
	"errors"
	"testing"
)

func strPtr(s string) *string { return &s }

func TestNormalizePhoneInternationalForms(t *testing.T) {
	cases := map[string]string{
		"+33 6 39 98 01 02":       "+33639980102",
		"+33.6.39.98.01.02":       "+33639980102",
		"+33-6-39-98-01-02":       "+33639980102",
		"+33 (0) 6 39 98 01 02":   "+33639980102",
		"+33 (0)6 39 98 01 02":    "+33639980102",
		"00 33 6 39 98 01 02":     "+33639980102",
		"00 33 (0) 6 39 98 01 02": "+33639980102",
		"+1 (202) 555-0142":       "+12025550142",
		"001 202 555 0142":        "+12025550142",
		"+39 02 5550 1234":        "+390255501234",
		"+351 21 555 0100":        "+351215550100",
	}
	for input, want := range cases {
		got, err := NormalizePhoneNumber(input, nil, "")
		if err != nil || got != want {
			t.Errorf("NormalizePhoneNumber(%q) = %q, %v; want %q", input, got, err, want)
		}
		if tried, ok := TryNormalizePhoneNumber(input, nil, ""); !ok || tried != want {
			t.Errorf("TryNormalizePhoneNumber(%q) = %q, %v; want %q", input, tried, ok, want)
		}
	}
}

func TestNormalizePhoneNationalForms(t *testing.T) {
	cases := []struct {
		input string
		code  string
		want  string
	}{
		{"06 39 98 01 02", "33", "+33639980102"},
		{"06.39.98.01.02", "+33", "+33639980102"},
		{"01-42-68-53-00", "33", "+33142685300"},
		{"(202) 555-0142", "1", "+12025550142"},
		{"202.555.0199", "+1", "+12025550199"},
		{"02 5550 1234", "39", "+390255501234"},
	}
	for _, tc := range cases {
		// an explicit code, and the same number through the configured default
		got, err := NormalizePhoneNumber(tc.input, strPtr(tc.code), "")
		if err != nil || got != tc.want {
			t.Errorf("explicit %q on %q = %q, %v; want %q", tc.code, tc.input, got, err, tc.want)
		}
		got, err = NormalizePhoneNumber(tc.input, nil, tc.code)
		if err != nil || got != tc.want {
			t.Errorf("default %q on %q = %q, %v; want %q", tc.code, tc.input, got, err, tc.want)
		}
	}
}

func TestNormalizePhoneRefusals(t *testing.T) {
	cases := []struct {
		input string
		code  *string
	}{
		{"", nil},
		{"   ", nil},
		{"06 39 98 01 02", nil},          // national without a country code
		{"06 39 98 01 02", strPtr("")},   // explicit empty code
		{"3639", strPtr("33")},           // short code
		{"112", strPtr("33")},            // emergency short code
		{"0800", strPtr("33")},           // short 0-prefixed number
		{"+331234", nil},                 // too short after +
		{"+1234567890123456", nil},       // 16 digits
		{"+033639980102", nil},           // leading 0 after +
		{"00033639980102", nil},          // 000 is +0...
		{"BANKALERT", strPtr("33")},      // alphanumeric sender
		{"InfoSMS", nil},                 // alphanumeric sender
		{"+3363998010A", nil},            // letter inside
		{"+33 6 39 98 01 02 / 03", nil},  // disallowed punctuation
		{"*31#0639980102", strPtr("33")}, // service prefix symbols
		{"06+39980102", strPtr("33")},    // misplaced +
		{"639980102", strPtr("33")},      // national without the leading 0
		{"555-0142", strPtr("1")},        // 7-digit local number
		{"02025550142", strPtr("1")},     // US number with a leading 0
		{"00 1234", nil},                 // short international
		{"0 0 639980102", strPtr("33")},  // double 0 national
	}
	for _, tc := range cases {
		if got, err := NormalizePhoneNumber(tc.input, tc.code, ""); err == nil {
			t.Errorf("(%q) must be refused, got %q", tc.input, got)
		} else if !errors.Is(err, ErrInvalidPhoneNumber) {
			t.Errorf("(%q) refusal is ErrInvalidPhoneNumber: %v", tc.input, err)
		}
		if got, ok := TryNormalizePhoneNumber(tc.input, tc.code, ""); ok {
			t.Errorf("(%q) try must answer false, got %q", tc.input, got)
		}
	}
}

func TestValidateCountryCode(t *testing.T) {
	for code, want := range map[string]string{"": "", "33": "33", "+33": "33", "1": "1", "39": "39", " 351 ": "351"} {
		got, err := ValidateCountryCode(code)
		if err != nil || got != want {
			t.Errorf("ValidateCountryCode(%q) = %q, %v; want %q", code, got, err, want)
		}
	}
	for _, bad := range []string{"0", "033", "1234", "fr", "++33", "+ 33", "3a"} {
		if _, err := ValidateCountryCode(bad); !errors.Is(err, ErrInvalidCountryCode) {
			t.Errorf("ValidateCountryCode(%q) refused as invalid code: %v", bad, err)
		}
	}
	// a bad explicit code refuses the number as invalid too
	if _, err := NormalizePhoneNumber("06 39 98 01 02", strPtr("033"), ""); !errors.Is(err, ErrInvalidPhoneNumber) {
		t.Fatalf("a bad code is an invalid number: %v", err)
	}
}
