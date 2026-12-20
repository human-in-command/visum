// Who a Google Messages sender is: phone numbers read only from fields that hold a number (never a display name, a
// short code, an alphanumeric sender, a bot or an e-mail), and the display name kept only as a label.

package gmessages

import (
	"regexp"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const unknownSenderMarker = "UNKNOWN_SENDER!"

var (
	bidiRe          = regexp.MustCompile("[\u200e\u200f\u202a-\u202e\u2066-\u2069\ufeff]+")
	letterRe        = regexp.MustCompile(`[A-Za-z]`)
	phoneSeparators = regexp.MustCompile(`[\s.\-()]+`)
	numericFormRe   = regexp.MustCompile(`^[\d+\s.\-()]+$`)

	nanpTollFree = []string{"+1800", "+1833", "+1844", "+1855", "+1866", "+1877", "+1888"}

	nonPhoneTypes = map[string]bool{
		"email": true, "bot": true, "penpal_bot": true, "unknown_sender": true, "unknown_dialable": true,
		"phone_short_no_country": true, "phone_short_with_country": true, "phone_emergency": true,
		"satellite_esp": true, "phone_toll_free": true, "alpha_short_no_country": true,
		"alpha_short_with_country": true, "phone_invalid_too_short": true, "phone_invalid_too_long": true,
		"phone_invalid_length": true, "phone_invalid_country_code": true,
	}
	ignoredChatStatuses = map[string]bool{"deleted": true, "spam": true, "blocked": true, "trash": true}
)

// cleanText strips the invisible BiDi marks and the spaces around a text.
func cleanText(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(bidiRe.ReplaceAllString(wire.RawString(v), ""))
}

func compactNumber(text string) string {
	s := cleanText(text)
	if s == "" {
		return ""
	}
	return phoneSeparators.ReplaceAllString(s, "")
}

// phoneReader reads phone numbers with the default country code of the owner.
type phoneReader struct{ defaultCountryCode string }

func (p phoneReader) normalize(text string) (string, bool) {
	return core.TryNormalizePhoneNumber(text, nil, p.defaultCountryCode)
}

func isPhoneType(identifierType string) bool {
	t := strings.ToLower(strings.TrimSpace(identifierType))
	if t == "" {
		return true
	}
	if nonPhoneTypes[t] {
		return false
	}
	return !strings.HasPrefix(t, "alpha_") && !strings.HasPrefix(t, "phone_short") &&
		!strings.HasPrefix(t, "phone_invalid") && !strings.HasSuffix(t, "_bot")
}

// isNonPhoneIdentifier is true for the unknown-sender marker, an e-mail, a `.goog` bot, an alphanumeric sender and a bare
// short code of six digits or fewer.
func isNonPhoneIdentifier(raw string) bool {
	s := cleanText(raw)
	if s == "" {
		return false
	}
	if s == unknownSenderMarker || strings.Contains(s, "@") || strings.HasSuffix(strings.ToLower(s), ".goog") ||
		letterRe.MatchString(s) {
		return true
	}
	compact := compactNumber(s)
	return compact != "" && !strings.HasPrefix(compact, "+") && !strings.HasPrefix(compact, "00") &&
		wire.IsAllDigits(compact) && len(compact) <= 6
}

// isShortOrServiceNumber is true for the toll-free, service and closed-plan short numbers of +33 and +1.
func isShortOrServiceNumber(e164 string) bool {
	switch {
	case strings.HasPrefix(e164, "+33"):
		return len(e164) < 12 || (len(e164) == 12 && strings.HasPrefix(e164, "+338"))
	case strings.HasPrefix(e164, "+1"):
		if len(e164) < 12 {
			return true
		}
		if len(e164) != 12 {
			return false
		}
		for _, prefix := range nanpTollFree {
			if strings.HasPrefix(e164, prefix) {
				return true
			}
		}
	}
	return false
}

// participantPhone is the E.164 number of a participant, from number fields only; "" when there is none.
func (p phoneReader) participantPhone(number, formatted, identifierType any) string {
	if !isPhoneType(wire.RawString(identifierType)) {
		return ""
	}
	principal := cleanText(number)
	if principal != "" && isNonPhoneIdentifier(principal) {
		return ""
	}
	for _, candidate := range []string{principal, cleanText(formatted)} {
		if candidate == "" || isNonPhoneIdentifier(candidate) {
			continue
		}
		if phone, ok := p.normalize(candidate); ok {
			if isShortOrServiceNumber(phone) {
				return ""
			}
			return phone
		}
	}
	return ""
}

// isNumberName is true when text is empty or only a raw or formatted number, so not a contact name.
func (p phoneReader) isNumberName(text, phone, number, formatted string) bool {
	s := cleanText(text)
	if s == "" || s == unknownSenderMarker || numericFormRe.MatchString(s) {
		return true
	}
	if _, ok := p.normalize(s); ok {
		return true
	}
	if !letterRe.MatchString(s) {
		key := compactNumber(s)
		for _, ref := range []string{phone, number, formatted} {
			if r := compactNumber(ref); key != "" && r != "" && key == r {
				return true
			}
		}
	}
	return false
}
