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
		if ContainsCJK(word) {
			quoted[i] = `"` + SegmentCJKForFTS(word) + `"`
			continue
		}
		quoted[i] = fmt.Sprintf("%q", word)
	}
	return strings.Join(quoted, " "), nil
}

func wordRuns(text string) []string {
	out := []string{}
	var current []rune
	inCJK := false
	flush := func() {
		if len(current) > 0 {
			out = append(out, string(current))
			current = current[:0]
		}
	}
	for _, r := range text {
		if isSearchWordChar(r) {
			cjk := isCJKChar(r)
			if len(current) > 0 && cjk != inCJK {
				flush()
			}
			inCJK = cjk
			current = append(current, r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func MatchesAllFTSWords(subject, body, query string) bool {
	terms := wordRuns(query)
	if len(terms) == 0 {
		return false
	}
	segSubject := CleanSearchText(SegmentCJKForFTS(subject))
	segBody := CleanSearchText(SegmentCJKForFTS(body))
	tokens := map[string]bool{}
	for _, field := range []string{subject, body} {
		for _, tok := range wordRuns(field) {
			if !ContainsCJK(tok) {
				tokens[WithoutAccent(tok)] = true
			}
		}
	}
	for _, term := range terms {
		if ContainsCJK(term) {
			seg := SegmentCJKForFTS(term)
			if !strings.Contains(segSubject, seg) && !strings.Contains(segBody, seg) {
				return false
			}
			continue
		}
		if !tokens[WithoutAccent(term)] {
			return false
		}
	}
	return true
}

func MessageSearchExcerpt(body, query string) string {
	masked := CleanSearchText(MaskSecrets(body))
	if masked == "" {
		return ""
	}
	runes := []rune(masked)
	start, end, ok := findExcerptTerm(runes, wordRuns(query))
	if !ok {
		return PreviewText(masked, 120)
	}
	const before = 40
	const after = 60
	winStart := max(0, start-before)
	winEnd := min(len(runes), end+after)
	var out strings.Builder
	if winStart > 0 {
		out.WriteString("…")
	}
	out.WriteString(string(runes[winStart:start]))
	out.WriteByte('[')
	out.WriteString(string(runes[start:end]))
	out.WriteByte(']')
	out.WriteString(string(runes[end:winEnd]))
	if winEnd < len(runes) {
		out.WriteString("…")
	}
	return out.String()
}

func findExcerptTerm(bodyRunes []rune, terms []string) (int, int, bool) {
	if len(terms) == 0 {
		return 0, 0, false
	}
	lowerBody := make([]rune, len(bodyRunes))
	for i, r := range bodyRunes {
		lowerBody[i] = unicode.ToLower(r)
	}
	bestStart, bestEnd := -1, -1
	for _, term := range terms {
		termRunes := []rune(term)
		if len(termRunes) == 0 || len(termRunes) > len(lowerBody) {
			continue
		}
		for i, r := range termRunes {
			termRunes[i] = unicode.ToLower(r)
		}
		pos := indexRuneSlice(lowerBody, termRunes)
		if pos >= 0 && (bestStart < 0 || pos < bestStart || (pos == bestStart && pos+len(termRunes) > bestEnd)) {
			bestStart = pos
			bestEnd = pos + len(termRunes)
		}
	}
	if bestStart < 0 {
		return 0, 0, false
	}
	return bestStart, bestEnd, true
}

func indexRuneSlice(haystack, needle []rune) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		matched := true
		for j, nr := range needle {
			if haystack[i+j] != nr {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}
