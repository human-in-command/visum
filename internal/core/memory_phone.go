// E.164 phone numbers (ported from `assistant/noyau/telephone.py`): pure normalization, no
// network, no database. The default country code comes from `[general] default_country_code`
// (empty by default: no country code is ever guessed). An ambiguous, short or alphanumeric
// sender is refused, never repaired.

package core

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// ErrInvalidPhoneNumber refuses a text that is not a normalizable E.164 number
// (`telephone.NumeroInvalide`).
var ErrInvalidPhoneNumber = errors.New("phone number cannot be normalized to E.164")

// The kinds of a phone refusal: where the normalization failed, so a write can render the
// catalogue message of `telephone.normaliser` with the right parameters.
const (
	PhoneRefusalEmpty             = "empty"
	PhoneRefusalChars             = "chars"
	PhoneRefusalInternational     = "international"
	PhoneRefusalCountryCodeNeeded = "country_code"
	PhoneRefusalNational          = "national"
)

// PhoneRefusal is the structured refusal of NormalizePhoneNumber: the kind of failure, and the
// human error it carries.
type PhoneRefusal struct {
	Kind string
	Err  error
}

func (r *PhoneRefusal) Error() string { return r.Err.Error() }

// Unwrap keeps the catalogue error: `errors.Is(err, ErrInvalidPhoneNumber)` still holds.
func (r *PhoneRefusal) Unwrap() error { return ErrInvalidPhoneNumber }

// PhoneRefusalFailure renders the catalogue refusal of a phone normalization failure, exactly as
// `telephone.normaliser` raises it (`ErreurUsage(str(e))`): the translated message, with the text
// as given and the country code applied. An error that is not a PhoneRefusal passes through.
func PhoneRefusalFailure(failure error, text, defaultCode string, tr *Translator) error {
	var refusal *PhoneRefusal
	if !errors.As(failure, &refusal) {
		return failure
	}
	code, err := ValidateCountryCode(defaultCode)
	if err != nil {
		code = ""
	}
	switch refusal.Kind {
	case PhoneRefusalEmpty:
		return &AppError{Code: "usage", Reason: tr.T("msg.telephone.empty")} //nolint:misspell // internal error code
	case PhoneRefusalChars:
		return &AppError{Code: "usage", Reason: tr.T("msg.telephone.invalid_chars", StringParam("texte", text))} //nolint:misspell // locale parameter name
	case PhoneRefusalInternational:
		return &AppError{Code: "usage", Reason: tr.T("msg.telephone.invalid_international", StringParam("texte", text))} //nolint:misspell // locale parameter name
	case PhoneRefusalCountryCodeNeeded:
		return &AppError{Code: "usage", Reason: tr.T("msg.telephone.country_code_required", StringParam("texte", text))} //nolint:misspell // locale parameter name
	case PhoneRefusalNational:
		return &AppError{Code: "usage", Reason: tr.T("msg.telephone.invalid_national",
			StringParam("texte", text), StringParam("indicatif", code))} //nolint:misspell // locale parameter name
	default:
		return &AppError{Code: "usage", Reason: refusal.Err.Error()}
	}
}

// ErrInvalidCountryCode refuses a country code outside 1 to 3 digits not starting with 0 (the
// ValueError of `telephone._valider_indicatif`).
var ErrInvalidCountryCode = errors.New("invalid country code")

var countryCodePattern = regexp.MustCompile(`^[1-9][0-9]{0,2}$`)

// zeroInParens is the "(0)" a caller writes after the country code of an international number
// (`_RE_ZERO_PARENTHESES`).
var zeroInParens = regexp.MustCompile(`^([\s.\-]*[1-9][0-9]{0,2}[\s.\-]*)\(\s*0\s*\)`)

// ValidateCountryCode reads a configured country code (« 33 », « +33 », « 1 »…) and answers
// its digits without the plus, "" for an empty code. Anything else is refused.
func ValidateCountryCode(code string) (string, error) {
	brut := strings.TrimSpace(code)
	if brut == "" {
		return "", nil
	}
	digits := strings.TrimPrefix(brut, "+")
	if !countryCodePattern.MatchString(digits) {
		return "", fmt.Errorf("%w: %q", ErrInvalidCountryCode, code)
	}
	return digits, nil
}

// phoneCharsAllowed is the alphabet of a number: digits, plus, and the usual separators
// (`_RE_CARACTERES`).
func phoneCharsAllowed(s string) bool {
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r == '+', r == '.', r == '-', r == '(', r == ')':
		default:
			if !unicode.IsSpace(r) {
				return false
			}
		}
	}
	return true
}

// stripPhoneSeparators drops spaces, dots, hyphens and parentheses (`_RE_SEPARATEURS`).
func stripPhoneSeparators(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == ' ' || r == '.' || r == '-' || r == '(' || r == ')' || unicode.IsSpace(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// NormalizePhoneNumber normalizes text to E.164 (« +<8..15 digits ») or refuses it:
//
//   - spaces, dots, hyphens and parentheses go (and « (0) » right after a « + » or « 00 »);
//   - « 00 » at the head is worth « + »;
//   - any letter or other sign is refused, and « + » is allowed only at the head;
//   - after « + »: 8 to 15 digits, none leading with 0;
//   - national form: a country code is required — countryCode when it is given (an empty
//     string included), else defaultCountryCode; a leading 0 drops one zero, except for
//     country code 39 which keeps it; country code 1 takes exactly 10 digits.
//
// Pure: the caller resolves which code applies and passes both.
func NormalizePhoneNumber(text string, countryCode *string, defaultCountryCode string) (string, error) {
	fail := func(kind, reason string) (string, error) {
		return "", &PhoneRefusal{Kind: kind, Err: fmt.Errorf("%w: %s", ErrInvalidPhoneNumber, reason)}
	}
	s := strings.TrimSpace(text)
	if s == "" {
		return fail(PhoneRefusalEmpty, "empty number")
	}
	if !phoneCharsAllowed(s) || strings.Contains(s[1:], "+") {
		return fail(PhoneRefusalChars, "invalid characters")
	}

	rest := s
	international := false
	switch {
	case strings.HasPrefix(s, "+"):
		rest, international = s[1:], true
	case strings.HasPrefix(s, "00"):
		rest, international = s[2:], true
	}

	if international {
		rest = zeroInParens.ReplaceAllString(rest, "$1")
		digits := stripPhoneSeparators(rest)
		if len(digits) < 8 || len(digits) > 15 || strings.HasPrefix(digits, "0") {
			return fail(PhoneRefusalInternational, "invalid international number")
		}
		return "+" + digits, nil
	}

	codeText := defaultCountryCode
	if countryCode != nil {
		codeText = *countryCode
	}
	code, err := ValidateCountryCode(codeText)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidPhoneNumber, err)
	}
	if code == "" {
		return fail(PhoneRefusalCountryCodeNeeded, "a country code is required for a national number")
	}

	digits := stripPhoneSeparators(rest)
	if digits == "" {
		return fail(PhoneRefusalEmpty, "empty number")
	}
	var national string
	switch {
	case code == "1":
		if len(digits) != 10 || strings.HasPrefix(digits, "0") {
			return fail(PhoneRefusalNational, "invalid national number for country code 1")
		}
		national = digits
	case strings.HasPrefix(digits, "0"):
		if code == "39" {
			national = digits
		} else {
			national = digits[1:]
			if national == "" || strings.HasPrefix(national, "0") {
				return fail(PhoneRefusalNational, "invalid national number")
			}
		}
	default:
		return fail(PhoneRefusalNational, "invalid national number")
	}
	complete := code + national
	if len(complete) < 8 || len(complete) > 15 {
		return fail(PhoneRefusalNational, "invalid national number")
	}
	return "+" + complete, nil
}

// TryNormalizePhoneNumber is NormalizePhoneNumber for a best-effort read: "", false when the
// text is not a number (`telephone.essayer`).
func TryNormalizePhoneNumber(text string, countryCode *string, defaultCountryCode string) (string, bool) {
	normalized, err := NormalizePhoneNumber(text, countryCode, defaultCountryCode)
	if err != nil {
		return "", false
	}
	return normalized, true
}
