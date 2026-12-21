// Who a Google Messages sender is: an E.164 phone read only from fields that hold a number (never a display name, a
// bot or an e-mail), and the display name kept only as a label. A sender that is no valid E.164 number (a short code,
// an alphanumeric sender, a toll-free label) keeps its cleaned identifier as its messaging identity instead of being
// silently dropped (visum#669).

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

	nonPhoneTypes = map[string]bool{
		"email": true, "bot": true, "penpal_bot": true, "unknown_sender": true, "unknown_dialable": true,
		"phone_emergency": true, "satellite_esp": true, "phone_invalid_too_short": true,
		"phone_invalid_too_long": true, "phone_invalid_length": true, "phone_invalid_country_code": true,
	}
	// noIdentityTypes are the source-declared identifier types that are no contact identity at all (an e-mail, a bot,
	// the unknown-sender marker); every other type keeps at least its cleaned identifier (visum#669).
	noIdentityTypes = map[string]bool{
		"email": true, "bot": true, "penpal_bot": true, "unknown_sender": true, "unknown_dialable": true,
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
	return true
}

// participantPhone is the E.164 number of a participant, from number fields only; "" when there is none.
func (p phoneReader) participantPhone(number, formatted, identifierType any) string {
	if !isPhoneType(wire.RawString(identifierType)) {
		return ""
	}
	for _, candidate := range []string{cleanText(number), cleanText(formatted)} {
		if candidate == "" {
			continue
		}
		if phone, ok := p.normalize(candidate); ok {
			return phone
		}
	}
	return ""
}

// fallbackIdentifier is the cleaned identifier of a sender that is no valid E.164 number (a short code, an
// alphanumeric sender, a toll-free label), kept as the messaging identity so the sender is never silently dropped
// (visum#669). A numeric identifier is compacted (separators dropped) so one number written two ways stays one
// identity. Empty only for the types that are no contact identity at all.
func (p phoneReader) fallbackIdentifier(number, formatted, identifierType any) string {
	if noIdentityTypes[strings.ToLower(strings.TrimSpace(wire.RawString(identifierType)))] {
		return ""
	}
	for _, candidate := range []string{cleanText(number), cleanText(formatted)} {
		if candidate == "" || candidate == unknownSenderMarker {
			continue
		}
		if numericFormRe.MatchString(candidate) {
			return compactNumber(candidate)
		}
		return candidate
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
