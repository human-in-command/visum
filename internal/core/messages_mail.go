// Read-only mail helpers (ported from the reading half of `assistant/noyau/mail.py` and the search query
// of `services_etat.requete_fts`), pure: address normalization and domains, the configured blocklist, the
// attachments-to-list signal, and the safe free-text query. Outbound mail composition and its pre-flight
// seal belong to the sending units, not here.

package core

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// mailAddressPart is one address part's negated class: one @, the Python `\s` set (`guardSpaceSet`: Go's `\s` is
// ASCII only) and the separators a plausible address excludes.
var mailAddressPart = "[^@" + guardSpaceSet + "<>,;\"']"

// The address shape of the reference: no spaces or separators around one @ and a dot in the domain.
var mailAddressPattern = regexp.MustCompile("^" + mailAddressPart + "+@" + mailAddressPart + "+\\." + mailAddressPart + "+$")

// NormalizeMailAddress is a lower-case trimmed address, or false when it is not a plausible address.
func NormalizeMailAddress(address string) (string, bool) {
	normalized := lowerText(pythonStrip(address))
	if mailAddressPattern.MatchString(normalized) {
		return normalized, true
	}
	return "", false
}

// MailDomain is the domain of an address, or false when the address is unreadable.
func MailDomain(address string) (string, bool) {
	normalized, ok := NormalizeMailAddress(address)
	if !ok {
		return "", false
	}
	at := strings.LastIndex(normalized, "@")
	return normalized[at+1:], true
}

// MailRecipients is the three declared roles of a mail, for the read-side checks.
type MailRecipients struct {
	To  []string `json:"to,omitempty"`
	Cc  []string `json:"cc,omitempty"`
	Bcc []string `json:"bcc,omitempty"`
}

// DomainAlert is one recipient outside a domain.
type DomainAlert struct {
	Address string `json:"address"`
	Role    string `json:"role"`
}

// DomainAlerts is the recipients outside the owner domain (a warning, never a block). An unknown owner
// domain flags everyone.
func DomainAlerts(recipients MailRecipients, ownerDomain string) []DomainAlert {
	domain := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(ownerDomain, "@")))
	out := []DomainAlert{}
	for _, role := range []struct {
		name      string
		addresses []string
	}{{"to", recipients.To}, {"cc", recipients.Cc}, {"bcc", recipients.Bcc}} {
		for _, address := range role.addresses {
			recipientDomain, ok := MailDomain(address)
			if domain == "" || !ok || recipientDomain != domain {
				out = append(out, DomainAlert{Address: address, Role: role.name})
			}
		}
	}
	return out
}

// ParseBlocklist reads the configured blocklist value (comma, semicolon or space separated) to patterns.
func ParseBlocklist(text string) []string {
	fields := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	})
	out := []string{}
	for _, field := range fields {
		if field != "" {
			out = append(out, field)
		}
	}
	return out
}

// BlocklistHit is one blocked recipient and the pattern that matched it.
type BlocklistHit struct {
	Address string `json:"address"`
	Pattern string `json:"pattern"`
	Role    string `json:"role"`
}

// BlocklistHits is the recipients a blocklist pattern matches: an exact address when the pattern holds
// an @ past any leading one, else the domain and its subdomains.
func BlocklistHits(recipients MailRecipients, patterns []string) []BlocklistHit {
	cleaned := []string{}
	for _, pattern := range patterns {
		pattern = strings.ToLower(strings.TrimSpace(pattern))
		if pattern != "" {
			cleaned = append(cleaned, pattern)
		}
	}
	out := []BlocklistHit{}
	for _, role := range []struct {
		name      string
		addresses []string
	}{{"to", recipients.To}, {"cc", recipients.Cc}, {"bcc", recipients.Bcc}} {
		for _, address := range role.addresses {
			lowered := strings.ToLower(address)
			for _, pattern := range cleaned {
				matched := false
				if strings.Contains(strings.TrimPrefix(pattern, "@"), "@") {
					matched = lowered == pattern
				} else {
					domain := strings.TrimPrefix(pattern, "@")
					recipientDomain, ok := MailDomain(lowered)
					matched = ok && (recipientDomain == domain || strings.HasSuffix(recipientDomain, "."+domain))
				}
				if matched {
					out = append(out, BlocklistHit{Address: address, Pattern: pattern, Role: role.name})
					break
				}
			}
		}
	}
	return out
}

// AttachmentsToList is the signal that a mail has attachments and none is known: the history shows
// "attachments not listed", never an empty list read as "no attachment".
func AttachmentsToList(hasAttachments bool, knownCount int) bool {
	return hasAttachments && knownCount == 0
}

// HasInlineMark reports whether an attachment is an inline image (it carries a content id).
func HasInlineMark(contentID *string) bool {
	return contentID != nil && *contentID != ""
}

// FTSQuery is a safe free-text query for the message index: each word quoted, joined as an AND. An empty
// text is refused.
func FTSQuery(text string) (string, error) {
	words := wordRuns(text)
	if len(words) == 0 {
		return "", fmt.Errorf("empty search text")
	}
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = fmt.Sprintf("%q", word)
	}
	return strings.Join(quoted, " "), nil
}

// wordRuns splits a text into its word runs, in order.
func wordRuns(text string) []string {
	out := []string{}
	var current []rune
	flush := func() {
		if len(current) > 0 {
			out = append(out, string(current))
			current = current[:0]
		}
	}
	for _, r := range text {
		if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.In(r, unicode.Mn, unicode.Mc) {
			current = append(current, r)
		} else {
			flush()
		}
	}
	flush()
	return out
}
