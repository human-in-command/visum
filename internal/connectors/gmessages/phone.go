// A sender that is no valid E.164 number keeps its cleaned identifier, never silently dropped (visum#669).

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
	// Types that are no contact identity at all (visum#669): every other type keeps its cleaned identifier.
	noIdentityTypes = map[string]bool{
		"email": true, "bot": true, "penpal_bot": true, "unknown_sender": true, "unknown_dialable": true,
	}
	ignoredChatStatuses = map[string]bool{"deleted": true, "spam": true, "blocked": true, "trash": true}
)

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

// Empty only for the types that are no contact identity at all.
// A numeric identifier is compacted, so one number written two ways stays one identity.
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
