// WhatsApp identifiers: normalizing a JID, validating a received reference before it enters a path, and turning a
// phone number or a chat target into a JID.

package whatsapp

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/human-in-command/visum/internal/core"
)

var (
	nonDigitsRe   = regexp.MustCompile(`\D`)
	validDomainRe = regexp.MustCompile(`^[a-z0-9.-]+$`)
)

// normalizeJID strips the `wa:` prefix and any device suffix (`:4@s.whatsapp.net` -> `@s.whatsapp.net`).
func normalizeJID(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, RefPrefix+":") {
		s = s[len(RefPrefix)+1:]
	}
	s = strings.TrimSpace(s)
	local, domain, hasAt := strings.Cut(s, "@")
	if !hasAt {
		before, _, _ := strings.Cut(s, ":")
		return strings.TrimSpace(before)
	}
	before, _, _ := strings.Cut(local, ":")
	local = strings.TrimSpace(before)
	domain = strings.ToLower(strings.TrimSpace(domain))
	if local == "" || domain == "" {
		return ""
	}
	return local + "@" + domain
}

// quotePath encodes one reference as a path segment the way Python's `quote(ref, safe="")` does: only letters, digits
// and `_.-~` stay as they are, so `@` becomes `%40`.
func quotePath(segment string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(segment); i++ {
		c := segment[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

func jidDomain(bareJID string) string {
	_, domain, ok := strings.Cut(bareJID, "@")
	if !ok {
		return ""
	}
	return domain
}

func jidLocal(bareJID string) string {
	local, _, ok := strings.Cut(bareJID, "@")
	if !ok {
		return bareJID
	}
	return local
}

func isIgnoredJID(bareJID string) bool {
	return bareJID == "status@broadcast" || jidDomain(bareJID) == "newsletter"
}

func isValidJID(bareJID string) bool {
	local, domain, ok := strings.Cut(bareJID, "@")
	if !ok || local == "" || domain == "" {
		return false
	}
	if !validDomainRe.MatchString(domain) || strings.Contains(domain, "..") {
		return false
	}
	return !hasUnsafeRefChars(local)
}

func isValidMessageID(id string) bool {
	if id == "" || id == "." || id == ".." {
		return false
	}
	return !hasUnsafeRefChars(id)
}

func hasUnsafeRefChars(s string) bool {
	if strings.Contains(s, "..") {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return true
		}
		if strings.ContainsRune(`/\?#%`, r) {
			return true
		}
	}
	return false
}

func chatType(bareJID string) string {
	if jidDomain(bareJID) == "g.us" {
		return core.ChannelTypeGroupChat
	}
	return core.ChannelTypeChat1a1
}

func messagingID(bareJID string) string {
	if bareJID == "" {
		return ""
	}
	return RefPrefix + ":" + bareJID
}

func phoneFromJID(bareJID string) string {
	if jidDomain(bareJID) != "s.whatsapp.net" {
		return ""
	}
	local := jidLocal(bareJID)
	if !isAllDigits(local) {
		return ""
	}
	phone, _ := core.TryNormalizePhoneNumber("+"+local, nil, "")
	return phone
}

func explicitPhone(raw any) string {
	s := stringField(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "00") {
		phone, _ := core.TryNormalizePhoneNumber(s, nil, "")
		return phone
	}
	digits := nonDigitsRe.ReplaceAllString(s, "")
	if len(digits) < 8 || len(digits) > 15 {
		return ""
	}
	phone, _ := core.TryNormalizePhoneNumber("+"+digits, nil, "")
	return phone
}

func parseJIDFromRef(ref, defaultCountryCode string) (string, bool) {
	s := strings.TrimSpace(ref)
	if s == "" {
		return "", false
	}
	if !strings.Contains(s, "@") {
		phone, ok := core.TryNormalizePhoneNumber(s, nil, defaultCountryCode)
		if !ok {
			return "", false
		}
		jid := strings.TrimPrefix(phone, "+") + "@s.whatsapp.net"
		return jid, isValidJID(jid)
	}
	jid := normalizeJID(s)
	return jid, isValidJID(jid)
}

func targetJIDFromChatTarget(target core.ChatTarget, defaultCountryCode string) (string, bool) {
	for _, candidate := range []string{target.Ref, target.User, target.Phone} {
		s := strings.TrimSpace(candidate)
		if s == "" {
			continue
		}
		if target.By == "telephone" && !strings.Contains(s, "@") { //nolint:misspell // identity kind shared with Python
			phone, ok := core.TryNormalizePhoneNumber(s, nil, defaultCountryCode)
			if !ok {
				return "", false
			}
			jid := strings.TrimPrefix(phone, "+") + "@s.whatsapp.net"
			return jid, isValidJID(jid)
		}
		if jid, ok := parseJIDFromRef(s, defaultCountryCode); ok {
			return jid, true
		}
	}
	return "", false
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
