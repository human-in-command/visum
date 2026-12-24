// Synthetic numbers only: no real person's number belongs in these tests.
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
		{"06 39 98 01 02", nil},
		{"06 39 98 01 02", strPtr("")},
		{"3639", strPtr("33")},
		{"112", strPtr("33")},
		{"0800", strPtr("33")},
		{"+331234", nil},
		{"+1234567890123456", nil},
		{"+033639980102", nil},
		{"00033639980102", nil},
		{"BANKALERT", strPtr("33")},
		{"InfoSMS", nil},
		{"+3363998010A", nil},
		{"+33 6 39 98 01 02 / 03", nil},
		{"*31#0639980102", strPtr("33")},
		{"06+39980102", strPtr("33")},
		{"639980102", strPtr("33")},
		{"555-0142", strPtr("1")},
		{"02025550142", strPtr("1")},
		{"00 1234", nil},
		{"0 0 639980102", strPtr("33")},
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
	if _, err := NormalizePhoneNumber("06 39 98 01 02", strPtr("033"), ""); !errors.Is(err, ErrInvalidPhoneNumber) {
		t.Fatalf("a bad code is an invalid number: %v", err)
	}
}
