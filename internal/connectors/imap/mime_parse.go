// Pure RFC-5322 and MIME parsing for the IMAP/SMTP adapter (ported from `assistant/connecteurs/imap/analyse.py`).
// Zero network, zero filesystem I/O, and zero system clock reads.

package imap

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/connectors/wire"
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
	s = core.UnescapeHTML(s)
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

func parseAddressList(raw string) []core.SourceRecipient {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	parser := mail.AddressParser{WordDecoder: &wire.HeaderWords}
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

type extractedMIME struct {
	body        string
	files       []core.SourceFile
	payloads    map[string][]byte
	icalUID     string
	meetingType string
}

type mimeAccumulator struct {
	cut    bool // the mail was read cut: a part its end broke off keeps what it holds
	out    extractedMIME
	plains []string
	htmls  []string
}

func extractMIMEParts(contentType, disposition, encoding string, body []byte, cut bool) extractedMIME {
	acc := &mimeAccumulator{cut: cut, out: extractedMIME{payloads: map[string][]byte{}}}
	acc.walkPart(contentType, disposition, encoding, body)
	acc.out.body = truncateRunes(acc.buildBody(), core.SourceBodyMaxRunes)
	return acc.out
}

func (a *mimeAccumulator) walkPart(ct, cd, cte string, raw []byte) {
	mediaType, params, err := mime.ParseMediaType(ct)
	if (err != nil && !errors.Is(err, mime.ErrInvalidMediaParameter)) || mediaType == "" {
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
		if readErr != nil && (!a.cut || !errors.Is(readErr, io.ErrUnexpectedEOF)) {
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
	if a.cut {
		raw = trimCutTransfer(raw, cte)
	}
	decoded := wire.DecodeTransfer(raw, cte)
	dispType, dispParams, _ := mime.ParseMediaType(cd)
	filename := wire.PartFileName(dispParams["filename"], params["name"])
	if strings.EqualFold(dispType, "attachment") || filename != "" {
		a.recordAttachment(mediaType, filename, decoded)
		return
	}
	switch mediaType {
	case "text/plain":
		a.plains = append(a.plains, wire.DecodeCharset(decoded, params["charset"]))
	case "text/html":
		a.htmls = append(a.htmls, wire.DecodeCharset(decoded, params["charset"]))
	case "text/calendar":
		a.recordCalendar(wire.DecodeCharset(decoded, params["charset"]))
	}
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

// ParseMessage normalizes a raw RFC-5322 email into a core.SourceMessage. authServID is the authserv-id of the
// owner's provider ("" when none is named): only its Authentication-Results decide DMARC.
func ParseMessage(ref string, raw []byte, flags, ownerAddrs []string, authServID string, fallbackNow time.Time) (core.SourceMessage, error) {
	return parseMessage(ref, raw, flags, ownerAddrs, authServID, fallbackNow, false)
}

// parseMessage is ParseMessage, with cut saying raw holds the beginning of the mail only.
func parseMessage(ref string, raw []byte, flags, ownerAddrs []string, authServID string, fallbackNow time.Time,
	cut bool) (core.SourceMessage, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return core.SourceMessage{}, fmt.Errorf("read rfc5322 message: %w", err)
	}
	bodyBytes, err := io.ReadAll(msg.Body)
	if err != nil {
		return core.SourceMessage{}, fmt.Errorf("read rfc5322 body: %w", err)
	}
	subject := strings.TrimSpace(wire.DecodeHeader(msg.Header.Get("Subject")))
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
		cut,
	)
	convRef := ThreadRef(msg.Header, subject)
	messageID := strings.TrimSpace(msg.Header.Get("Message-ID"))
	replyTo := strings.TrimSpace(msg.Header.Get("In-Reply-To"))
	facts := mailFacts(msg.Header, flags, fromOwner, extracted.meetingType != "", authServID)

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
		MailFacts:      facts,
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
		false,
	)
	return extracted.files, extracted.payloads, nil
}
