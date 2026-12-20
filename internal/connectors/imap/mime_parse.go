// Pure RFC-5322 and MIME parsing for the IMAP/SMTP adapter (ported from `assistant/connecteurs/imap/analyse.py`).
// Zero network, zero filesystem I/O, and zero system clock reads.

package imap

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

var publicDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true,
	"hotmail.fr": true, "live.com": true, "yahoo.com": true, "yahoo.fr": true,
	"icloud.com": true, "me.com": true, "mac.com": true, "fastmail.com": true,
	"fastmail.fm": true, "proton.me": true, "protonmail.com": true, "pm.me": true,
	"orange.fr": true, "wanadoo.fr": true, "free.fr": true, "sfr.fr": true,
	"laposte.net": true, "gmx.com": true, "gmx.fr": true,
}

var (
	reScriptBlock   = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>`)
	reStyleBlock    = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style>`)
	reBRTag         = regexp.MustCompile(`(?i)<br\s*/?>`)
	reBlockEndTag   = regexp.MustCompile(`(?i)</(?:p|div|li|tr|h[1-6])>`)
	reImgAlt        = regexp.MustCompile(`(?is)<img\b[^>]*?\balt\s*=\s*(?:"([^"]*)"|'([^']*)')[^>]*>`)
	reAnyTag        = regexp.MustCompile(`<[^>]+>`)
	reBlankRuns     = regexp.MustCompile(`\n{3,}`)
	reSubjectPrefix = regexp.MustCompile(`(?i)^\s*(?:(?:re|fwd|fw|tr|aw|sv)\s*:\s*)+`)
	reLineFold      = regexp.MustCompile(`\r?\n[ \t]`)
	reLineBreak     = regexp.MustCompile(`\r\n|\n|\r`)
)

// InternalDomain returns the domain of address if it is not a well-known public webmail provider, or "" otherwise.
func InternalDomain(address string) string {
	addr := strings.TrimSpace(strings.ToLower(address))
	at := strings.IndexByte(addr, '@')
	if at < 0 {
		return ""
	}
	domain := addr[at+1:]
	if publicDomains[domain] {
		return ""
	}
	return domain
}

// HTMLToText turns an HTML fragment into readable plain text, preserving line breaks and image alt attributes.
func HTMLToText(source string) string {
	s := reScriptBlock.ReplaceAllString(source, "")
	s = reStyleBlock.ReplaceAllString(s, "")
	s = reBRTag.ReplaceAllString(s, "\n")
	s = reBlockEndTag.ReplaceAllString(s, "\n")
	s = reImgAlt.ReplaceAllStringFunc(s, func(match string) string {
		sub := reImgAlt.FindStringSubmatch(match)
		alt := sub[1]
		if alt == "" {
			alt = sub[2]
		}
		return " " + strings.TrimSpace(alt) + " "
	})
	s = reAnyTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t\r")
	}
	joined := strings.Join(lines, "\n")
	return strings.TrimSpace(reBlankRuns.ReplaceAllString(joined, "\n\n"))
}

// NormalizeSubject strips reply/forward prefixes, lowercases, and collapses whitespace.
func NormalizeSubject(subject string) string {
	stripped := reSubjectPrefix.ReplaceAllString(subject, "")
	return strings.Join(strings.Fields(strings.ToLower(stripped)), " ")
}

// ThreadRef computes a deterministic conversation identifier (`thread:<16hex>`) from References, In-Reply-To,
// Message-ID, or normalized subject.
func ThreadRef(headers mail.Header, subject string) string {
	var key string
	if refs := strings.Fields(headers.Get("References")); len(refs) > 0 {
		key = strings.Trim(refs[0], "<>")
	}
	if key == "" {
		key = strings.Trim(strings.TrimSpace(headers.Get("In-Reply-To")), "<>")
	}
	if key == "" {
		key = strings.Trim(strings.TrimSpace(headers.Get("Message-ID")), "<>")
	}
	if key == "" {
		key = NormalizeSubject(subject)
	}
	if key == "" {
		key = "inconnu"
	}
	sum := sha256.Sum256([]byte(key))
	return "thread:" + hex.EncodeToString(sum[:])[:16]
}

// ExtractICal extracts the first VEVENT UID (outside any VALARM) and METHOD (request/cancel) from an iCalendar payload.
func ExtractICal(ics string) (uid, meetingType string) {
	if ics == "" {
		return "", ""
	}
	unfolded := reLineFold.ReplaceAllString(ics, "")
	inEvent, inAlarm := false, false
	for _, rawLine := range reLineBreak.Split(unfolded, -1) {
		line := strings.TrimSpace(rawLine)
		upper := strings.ToUpper(line)
		switch upper {
		case "BEGIN:VEVENT":
			inEvent, inAlarm = true, false
			continue
		case "END:VEVENT":
			inEvent, inAlarm = false, false
			continue
		case "BEGIN:VALARM":
			inAlarm = inEvent
			continue
		case "END:VALARM":
			inAlarm = false
			continue
		}
		if inAlarm {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		propPart := line[:colon]
		if semi := strings.IndexByte(propPart, ';'); semi >= 0 {
			propPart = propPart[:semi]
		}
		prop := strings.ToUpper(strings.TrimSpace(propPart))
		val := strings.TrimSpace(line[colon+1:])
		if prop == "METHOD" && meetingType == "" {
			switch strings.ToUpper(val) {
			case "REQUEST":
				meetingType = "request"
			case "CANCEL":
				meetingType = "cancel"
			}
		} else if prop == "UID" && inEvent && uid == "" && val != "" {
			uid = val
		}
	}
	return uid, meetingType
}

// windows1252Extra maps bytes 0x80..0x9F to Unicode runes; 0xA0..0xFF match Unicode code points directly.
var windows1252Extra = [32]rune{
	0x20AC, 0xFFFD, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0xFFFD, 0x017D, 0xFFFD,
	0xFFFD, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0xFFFD, 0x017E, 0x0178,
}

func decodeCharsetBytes(raw []byte, charset string) string {
	cs := strings.ToLower(strings.TrimSpace(charset))
	switch cs {
	case "", "utf-8", "utf8", "us-ascii", "ascii":
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	case "iso-8859-1", "latin1", "latin-1":
		var b strings.Builder
		b.Grow(len(raw))
		for _, ch := range raw {
			b.WriteRune(rune(ch))
		}
		return b.String()
	case "iso-8859-15", "latin9", "latin-9":
		var b strings.Builder
		b.Grow(len(raw))
		for _, ch := range raw {
			switch ch {
			case 0xA4:
				b.WriteRune('€')
			case 0xA6:
				b.WriteRune('Š')
			case 0xA8:
				b.WriteRune('š')
			case 0xB4:
				b.WriteRune('Ž')
			case 0xB8:
				b.WriteRune('ž')
			case 0xBC:
				b.WriteRune('Œ')
			case 0xBD:
				b.WriteRune('œ')
			case 0xBE:
				b.WriteRune('Ÿ')
			default:
				b.WriteRune(rune(ch))
			}
		}
		return b.String()
	case "windows-1252", "cp1252":
		var b strings.Builder
		b.Grow(len(raw))
		for _, ch := range raw {
			if ch >= 0x80 && ch <= 0x9F {
				b.WriteRune(windows1252Extra[ch-0x80])
			} else {
				b.WriteRune(rune(ch))
			}
		}
		return b.String()
	default:
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	}
}

var headerWordDecoder = mime.WordDecoder{
	CharsetReader: func(charset string, input io.Reader) (io.Reader, error) {
		raw, err := io.ReadAll(input)
		if err != nil {
			return nil, err
		}
		return strings.NewReader(decodeCharsetBytes(raw, charset)), nil
	},
}

func decodeHeaderWords(raw string) string {
	if raw == "" {
		return ""
	}
	decoded, err := headerWordDecoder.DecodeHeader(raw)
	if err != nil {
		return raw
	}
	return decoded
}

func parseAddressList(raw string) []core.SourceRecipient {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	parser := mail.AddressParser{WordDecoder: &headerWordDecoder}
	parsed, err := parser.ParseList(trimmed)
	if err != nil {
		// Fall back item by item when a malformed display name breaks full list parsing.
		parsed = nil
		for _, chunk := range strings.Split(trimmed, ",") {
			if addr, singleErr := parser.Parse(strings.TrimSpace(chunk)); singleErr == nil {
				parsed = append(parsed, addr)
			}
		}
	}
	seen := map[string]bool{}
	out := make([]core.SourceRecipient, 0, len(parsed))
	for _, addr := range parsed {
		normalized, ok := core.NormalizeMailAddress(addr.Address)
		if !ok || seen[normalized] {
			continue
		}
		seen[normalized] = true
		name := strings.TrimSpace(addr.Name)
		if name == "" {
			name = normalized
		}
		out = append(out, core.SourceRecipient{Name: name, Mail: normalized})
	}
	return out
}

func decodeTransferEncoding(raw []byte, encoding string) []byte {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		cleaned := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, string(raw))
		if decoded, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
			return decoded
		}
		if decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "=")); err == nil {
			return decoded
		}
		return raw
	case "quoted-printable":
		decoded, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(raw)))
		if err == nil {
			return decoded
		}
		return raw
	default:
		return raw
	}
}

type extractedMIME struct {
	body        string
	files       []core.SourceFile
	payloads    map[string][]byte
	icalUID     string
	meetingType string
}

type mimeAccumulator struct {
	out    extractedMIME
	plains []string
	htmls  []string
}

func extractMIMEParts(contentType, disposition, encoding string, body []byte) extractedMIME {
	acc := &mimeAccumulator{out: extractedMIME{payloads: map[string][]byte{}}}
	acc.walkPart(contentType, disposition, encoding, body)
	acc.out.body = truncateRunes(acc.buildBody(), core.SourceBodyMaxRunes)
	return acc.out
}

func (a *mimeAccumulator) walkPart(ct, cd, cte string, raw []byte) {
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil || mediaType == "" {
		mediaType = "text/plain"
		params = map[string]string{}
	}
	mediaType = strings.ToLower(mediaType)
	if strings.HasPrefix(mediaType, "multipart/") && params["boundary"] != "" {
		a.walkMultipart(mediaType, params["boundary"], raw)
		return
	}
	a.handleLeafPart(mediaType, params, cd, cte, raw)
}

func (a *mimeAccumulator) walkMultipart(mediaType, boundary string, raw []byte) {
	reader := multipart.NewReader(bytes.NewReader(raw), boundary)
	for {
		part, nextErr := reader.NextPart()
		if nextErr != nil {
			return
		}
		partBytes, readErr := io.ReadAll(part)
		_ = part.Close()
		if readErr != nil {
			continue
		}
		partCT := part.Header.Get("Content-Type")
		if partCT == "" && mediaType == "multipart/digest" {
			partCT = "message/rfc822"
		}
		a.walkPart(partCT, part.Header.Get("Content-Disposition"), part.Header.Get("Content-Transfer-Encoding"), partBytes)
	}
}

func (a *mimeAccumulator) handleLeafPart(mediaType string, params map[string]string, cd, cte string, raw []byte) {
	decoded := decodeTransferEncoding(raw, cte)
	dispType, dispParams, _ := mime.ParseMediaType(cd)
	filename := partFilename(dispParams["filename"], params["name"])
	if strings.EqualFold(dispType, "attachment") || filename != "" {
		a.recordAttachment(mediaType, filename, decoded)
		return
	}
	switch mediaType {
	case "text/plain":
		a.plains = append(a.plains, decodeCharsetBytes(decoded, params["charset"]))
	case "text/html":
		a.htmls = append(a.htmls, decodeCharsetBytes(decoded, params["charset"]))
	case "text/calendar":
		a.recordCalendar(decodeCharsetBytes(decoded, params["charset"]))
	}
}

func partFilename(dispName, paramName string) string {
	if name := strings.TrimSpace(decodeHeaderWords(dispName)); name != "" {
		return name
	}
	return strings.TrimSpace(decodeHeaderWords(paramName))
}

func (a *mimeAccumulator) recordAttachment(mediaType, filename string, decoded []byte) {
	idx := len(a.out.files) + 1
	id := fmt.Sprintf("part-%d", idx)
	if filename == "" {
		filename = fmt.Sprintf("piece-%d", idx)
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	a.out.files = append(a.out.files, core.SourceFile{
		ID:   id,
		Name: filename,
		Type: mediaType,
		Size: int64(len(decoded)),
	})
	a.out.payloads[id] = decoded
}

func (a *mimeAccumulator) recordCalendar(ics string) {
	if a.out.icalUID != "" {
		return
	}
	uid, mtype := ExtractICal(ics)
	if uid != "" {
		a.out.icalUID = uid
		a.out.meetingType = mtype
	} else if a.out.meetingType == "" && mtype != "" {
		a.out.meetingType = mtype
	}
}

func (a *mimeAccumulator) buildBody() string {
	var nonEmptyPlains []string
	for _, p := range a.plains {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			nonEmptyPlains = append(nonEmptyPlains, trimmed)
		}
	}
	if len(nonEmptyPlains) > 0 {
		return strings.Join(nonEmptyPlains, "\n\n")
	}
	var nonEmptyHTMLs []string
	for _, h := range a.htmls {
		if strings.TrimSpace(h) != "" {
			if converted := HTMLToText(h); converted != "" {
				nonEmptyHTMLs = append(nonEmptyHTMLs, converted)
			}
		}
	}
	return strings.Join(nonEmptyHTMLs, "\n\n")
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for idx := range s {
		if count == maxRunes {
			return s[:idx]
		}
		count++
	}
	return s
}

func parseDateUTC(raw string, fallback time.Time) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" {
		if parsed, err := mail.ParseDate(trimmed); err == nil {
			return core.ToUTCISO(parsed)
		}
	}
	return core.ToUTCISO(fallback)
}

// ParseMessage normalizes a raw RFC-5322 email into a core.SourceMessage.
func ParseMessage(ref string, raw []byte, ownerAddrs []string, fallbackNow time.Time) (core.SourceMessage, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return core.SourceMessage{}, fmt.Errorf("read rfc5322 message: %w", err)
	}
	bodyBytes, err := io.ReadAll(msg.Body)
	if err != nil {
		return core.SourceMessage{}, fmt.Errorf("read rfc5322 body: %w", err)
	}
	subject := strings.TrimSpace(decodeHeaderWords(msg.Header.Get("Subject")))
	fromList := parseAddressList(msg.Header.Get("From"))
	var authorName, authorMail string
	if len(fromList) > 0 {
		authorName, authorMail = fromList[0].Name, fromList[0].Mail
	}
	fromOwner := false
	for _, owner := range ownerAddrs {
		if addr := strings.TrimSpace(strings.ToLower(owner)); addr != "" && addr == authorMail {
			fromOwner = true
			break
		}
	}
	toList := parseAddressList(msg.Header.Get("To"))
	for i := range toList {
		toList[i].Role = "to"
	}
	ccList := parseAddressList(msg.Header.Get("Cc"))
	for i := range ccList {
		ccList[i].Role = "cc"
	}
	recipients := append(toList, ccList...)

	extracted := extractMIMEParts(
		msg.Header.Get("Content-Type"),
		msg.Header.Get("Content-Disposition"),
		msg.Header.Get("Content-Transfer-Encoding"),
		bodyBytes,
	)
	convRef := ThreadRef(msg.Header, subject)
	messageID := strings.TrimSpace(msg.Header.Get("Message-ID"))
	replyTo := strings.TrimSpace(msg.Header.Get("In-Reply-To"))

	return core.SourceMessage{
		ChannelRef:        convRef,
		Ref:               ref,
		ConversationRef:   convRef,
		InternetMessageID: messageID,
		ReplyToRef:        replyTo,
		Author: core.SourcePerson{
			Name: authorName,
			Mail: authorMail,
		},
		FromOwner:      fromOwner,
		ReceivedAt:     parseDateUTC(msg.Header.Get("Date"), fallbackNow),
		Subject:        subject,
		Body:           extracted.body,
		HasAttachments: len(extracted.files) > 0,
		Attachments:    extracted.files,
		Recipients:     recipients,
		ICalUID:        extracted.icalUID,
		MeetingType:    extracted.meetingType,
	}, nil
}

// ExtractAttachments extracts attachment metadata and payloads from raw RFC-5322 bytes.
func ExtractAttachments(raw []byte) ([]core.SourceFile, map[string][]byte, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, fmt.Errorf("read rfc5322 message: %w", err)
	}
	bodyBytes, err := io.ReadAll(msg.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("read rfc5322 body: %w", err)
	}
	extracted := extractMIMEParts(
		msg.Header.Get("Content-Type"),
		msg.Header.Get("Content-Disposition"),
		msg.Header.Get("Content-Transfer-Encoding"),
		bodyBytes,
	)
	return extracted.files, extracted.payloads, nil
}
