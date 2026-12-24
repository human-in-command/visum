package core

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Go's \s is ASCII only, so guardSpaceSet supplies the Python whitespace set.
var mailAddressPart = "[^@" + guardSpaceSet + "<>,;\"']"

var mailAddressPattern = regexp.MustCompile("^" + mailAddressPart + "+@" + mailAddressPart + "+\\." + mailAddressPart + "+$")

func NormalizeMailAddress(address string) (string, bool) {
	normalized := lowerText(pythonStrip(address))
	if mailAddressPattern.MatchString(normalized) {
		return normalized, true
	}
	return "", false
}

func MailDomain(address string) (string, bool) {
	normalized, ok := NormalizeMailAddress(address)
	if !ok {
		return "", false
	}
	at := strings.LastIndex(normalized, "@")
	return normalized[at+1:], true
}

type MailRecipients struct {
	To  []string `json:"to,omitempty"`
	Cc  []string `json:"cc,omitempty"`
	Bcc []string `json:"bcc,omitempty"`
}

type DomainAlert struct {
	Address string `json:"address"`
	Role    string `json:"role"`
}

// A warning, never a block. An unknown owner domain flags every recipient.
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

type BlocklistHit struct {
	Address string `json:"address"`
	Pattern string `json:"pattern"`
	Role    string `json:"role"`
}

// A pattern with an @ matches one address; any other matches the domain and its subdomains.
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

// Attachments exist but none is listed: shown as not listed, never read as no attachment.
func AttachmentsToList(hasAttachments bool, knownCount int) bool {
	return hasAttachments && knownCount == 0
}

func HasInlineMark(contentID *string) bool {
	return contentID != nil && *contentID != ""
}

// Each word is quoted and joined as AND, so the text cannot reach FTS syntax. An empty text is refused.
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
