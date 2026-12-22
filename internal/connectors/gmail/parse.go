// Pure Gmail payload and MIME parsers (ported from `assistant/connecteurs/gmail/analyse.py`): normalization to
// core.SourceMessage and core.SourceChannel, HTML-to-plain conversion, inline image extraction, address parsing, and
// inline iCalendar extraction. No network, no store, and no clock reads live here.

package gmail

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"mime"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	rootPartID   = "racine" //nolint:misspell // stored part id, shared with Python
	maxPartDepth = 32
)

var (
	otherCategoryLabels = []string{"CATEGORY_PROMOTIONS", "CATEGORY_SOCIAL", "CATEGORY_UPDATES", "CATEGORY_FORUMS"}
	discardedLabels     = []string{"DRAFT", "SPAM", "TRASH"}

	cidImageRe     = regexp.MustCompile(`(?is)<img\b[^>]*?\ssrc\s*=\s*(?:"cid:([^"]+)"|'cid:([^']+)')[^>]*>`)
	anyImgRe       = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	imgAltRe       = regexp.MustCompile(`(?is)\balt\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	muteBlocksRe   = regexp.MustCompile(`(?is)<style\b.*?</style\s*>|<script\b.*?</script\s*>|<head\b.*?</head\s*>|<title\b.*?</title\s*>`)
	blockTagsRe    = regexp.MustCompile(`(?i)</?(?:p|div|br|li|tr|h[1-4]|table|ul|ol|blockquote)\b[^>]*>`)
	anyTagRe       = regexp.MustCompile(`<[^>]+>`)
	blankRunRe     = regexp.MustCompile(`[ \t]+`)
	lineEdgesRe    = regexp.MustCompile(` *\n *`)
	emptyLinesRe   = regexp.MustCompile(`\n[ \t\n\r\f\v]*\n+`)
	charsetParamRe = regexp.MustCompile(`(?i)charset\s*=\s*"?([\w.:-]+)`)
	icalFoldRe     = regexp.MustCompile(`\r?\n[ \t]`)
	icalBreakRe    = regexp.MustCompile(`\r\n|\n|\r`)
)

type gmailMessage struct {
	ID           string     `json:"id"`
	ThreadID     string     `json:"threadId"`
	LabelIDs     []string   `json:"labelIds"`
	InternalDate string     `json:"internalDate"`
	Snippet      string     `json:"snippet"`
	Payload      *gmailPart `json:"payload"`
}

type gmailPart struct {
	PartID   string        `json:"partId"`
	MimeType string        `json:"mimeType"`
	Filename string        `json:"filename"`
	Headers  []gmailHeader `json:"headers"`
	Body     *gmailBody    `json:"body"`
	Parts    []gmailPart   `json:"parts"`
}

type gmailHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type gmailBody struct {
	AttachmentID string `json:"attachmentId"`
	Size         int64  `json:"size"`
	Data         string `json:"data"`
}

type partFetcher func(attachmentID string) (string, error)

// sourceClass classifies a message as "other" when Gmail assigns a non-Primary category tab, else "primary".
func sourceClass(labels []string) string {
	for _, label := range labels {
		if slices.Contains(otherCategoryLabels, label) {
			return core.SourceClassOther
		}
	}
	return core.SourceClassPrimary
}

func hasAnyLabel(labels []string, wanted ...string) bool {
	for _, label := range labels {
		if slices.Contains(wanted, label) {
			return true
		}
	}
	return false
}

func decodeBase64URL(encoded string) ([]byte, error) {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, encoded)
	cleaned = strings.TrimRight(cleaned, "=")
	if cleaned == "" {
		return nil, nil
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(cleaned); err == nil {
		return decoded, nil
	}
	return base64.RawStdEncoding.DecodeString(cleaned)
}

func headerMap(part *gmailPart) map[string]string {
	out := map[string]string{}
	if part == nil {
		return out
	}
	for _, h := range part.Headers {
		key := strings.ToLower(h.Name)
		if _, exists := out[key]; !exists {
			out[key] = h.Value
		}
	}
	return out
}

func parseAddresses(raw string) []core.SourcePerson {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	parser := mail.AddressParser{WordDecoder: &wire.HeaderWords}
	parsed, err := parser.ParseList(trimmed)
	if err != nil {
		parsed = nil
		for _, chunk := range splitAddressChunks(trimmed) {
			if addr, singleErr := parser.Parse(strings.TrimSpace(chunk)); singleErr == nil {
				parsed = append(parsed, addr)
			}
		}
	}
	out := make([]core.SourcePerson, 0, len(parsed))
	for _, addr := range parsed {
		mailAddr := strings.ToLower(strings.TrimSpace(addr.Address))
		if !strings.Contains(mailAddr, "@") {
			continue
		}
		out = append(out, core.SourcePerson{
			Name: strings.TrimSpace(addr.Name),
			Mail: mailAddr,
		})
	}
	return out
}

func splitAddressChunks(raw string) []string {
	var chunks []string
	var cur strings.Builder
	inQuotes, angleDepth := false, 0
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		switch {
		case ch == '\\' && inQuotes && i+1 < len(raw):
			cur.WriteByte(ch)
			i++
			cur.WriteByte(raw[i])
		case ch == '"':
			inQuotes = !inQuotes
			cur.WriteByte(ch)
		case ch == '<' && !inQuotes:
			angleDepth++
			cur.WriteByte(ch)
		case ch == '>' && !inQuotes && angleDepth > 0:
			angleDepth--
			cur.WriteByte(ch)
		case ch == ',' && !inQuotes && angleDepth == 0:
			chunks = append(chunks, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(ch)
		}
	}
	if cur.Len() > 0 {
		chunks = append(chunks, cur.String())
	}
	return chunks
}

func leafParts(payload *gmailPart) []*gmailPart {
	if payload == nil {
		return nil
	}
	return collectLeaves(payload, 0)
}

func collectLeaves(part *gmailPart, depth int) []*gmailPart {
	if len(part.Parts) == 0 || depth >= maxPartDepth {
		return []*gmailPart{part}
	}
	var out []*gmailPart
	for i := range part.Parts {
		out = append(out, collectLeaves(&part.Parts[i], depth+1)...)
	}
	return out
}

func partID(part *gmailPart) string {
	if part != nil && part.PartID != "" {
		return part.PartID
	}
	return rootPartID
}

func isAttachmentPart(part *gmailPart) bool {
	return part != nil && part.Filename != ""
}

func partCID(part *gmailPart) string {
	return strings.Trim(strings.TrimSpace(headerMap(part)["content-id"]), "<>")
}

func partCharset(part *gmailPart) string {
	ct := headerMap(part)["content-type"]
	if m := charsetParamRe.FindStringSubmatch(ct); len(m) > 1 {
		return m[1]
	}
	if _, params, err := mime.ParseMediaType(ct); err == nil && params["charset"] != "" {
		return params["charset"]
	}
	return "utf-8"
}

func describePart(part *gmailPart) core.SourceFile {
	var size int64
	if part.Body != nil {
		size = max(part.Body.Size, 0)
	}
	return core.SourceFile{
		ID:   partID(part),
		Name: strings.TrimSpace(wire.DecodeHeader(part.Filename)),
		Type: part.MimeType,
		Size: size,
	}
}

func decodePartText(part *gmailPart, fetch partFetcher) (string, error) {
	if part == nil || part.Body == nil {
		return "", nil
	}
	data := part.Body.Data
	if data == "" && part.Body.AttachmentID != "" && fetch != nil {
		var err error
		data, err = fetch(part.Body.AttachmentID)
		if err != nil {
			return "", err
		}
	}
	raw, _ := decodeBase64URL(data)
	return wire.DecodeCharset(raw, partCharset(part)), nil
}

func bodyAndFiles(payload *gmailPart, fetch partFetcher) (text string, files []core.SourceFile, images []core.SourceFile, err error) {
	leaves := leafParts(payload)
	var plainParts, htmlParts []*gmailPart
	for _, p := range leaves {
		if isAttachmentPart(p) {
			continue
		}
		switch strings.ToLower(p.MimeType) {
		case "text/plain":
			plainParts = append(plainParts, p)
		case "text/html":
			htmlParts = append(htmlParts, p)
		}
	}
	htmlContent, err := joinDecodedParts(htmlParts, fetch)
	if err != nil {
		return "", nil, nil, err
	}
	cids := extractCIDs(htmlContent)
	isImage := make([]bool, len(leaves))
	var imageParts []*gmailPart
	for i, p := range leaves {
		cid := partCID(p)
		if cid != "" && slices.Contains(cids, cid) && strings.HasPrefix(strings.ToLower(p.MimeType), "image/") {
			isImage[i] = true
			imageParts = append(imageParts, p)
		}
	}
	files = []core.SourceFile{}
	for i, p := range leaves {
		if isAttachmentPart(p) && !isImage[i] {
			files = append(files, describePart(p))
		}
	}
	plainRaw, err := joinDecodedParts(plainParts, fetch)
	if err != nil {
		return "", nil, nil, err
	}
	text = cleanSpaces(plainRaw)
	if text == "" {
		text = renderHTMLWithImages(htmlContent, imageParts)
	}
	images = make([]core.SourceFile, 0, len(imageParts))
	for i, p := range imageParts {
		file := describePart(p)
		file.Name = cmp.Or(file.Name, fmt.Sprintf("image-%d", i+1))
		images = append(images, file)
	}
	return text, files, images, nil
}

func joinDecodedParts(parts []*gmailPart, fetch partFetcher) (string, error) {
	if len(parts) == 0 {
		return "", nil
	}
	var out strings.Builder
	for i, p := range parts {
		chunk, err := decodePartText(p, fetch)
		if err != nil {
			return "", err
		}
		if i > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(chunk)
	}
	return out.String(), nil
}

func extractCIDs(htmlContent string) []string {
	var cids []string
	for _, m := range cidImageRe.FindAllStringSubmatch(htmlContent, -1) {
		cid := cmp.Or(m[1], m[2])
		if cid != "" && !slices.Contains(cids, cid) {
			cids = append(cids, cid)
		}
	}
	return cids
}

func renderHTMLWithImages(htmlContent string, imageParts []*gmailPart) string {
	if htmlContent == "" {
		return ""
	}
	numbers := make(map[string]int, len(imageParts))
	for i, p := range imageParts {
		if cid := partCID(p); cid != "" {
			if _, seen := numbers[cid]; !seen {
				numbers[cid] = i + 1
			}
		}
	}
	replaced := cidImageRe.ReplaceAllStringFunc(htmlContent, func(tag string) string {
		m := cidImageRe.FindStringSubmatch(tag)
		cid := cmp.Or(m[1], m[2])
		if n := numbers[cid]; n > 0 {
			return fmt.Sprintf(" [image %d] ", n)
		}
		return " "
	})
	return htmlToPlainText(replaced)
}

func htmlToPlainText(source string) string {
	if source == "" {
		return ""
	}
	t := muteBlocksRe.ReplaceAllString(source, "")
	t = anyImgRe.ReplaceAllStringFunc(t, func(tag string) string {
		if m := imgAltRe.FindStringSubmatch(tag); len(m) > 0 {
			alt := strings.TrimSpace(core.UnescapeHTML(cmp.Or(m[1], m[2])))
			if alt != "" {
				return " " + alt + " "
			}
		}
		return ""
	})
	t = blockTagsRe.ReplaceAllString(t, "\n")
	t = anyTagRe.ReplaceAllString(t, "")
	t = core.UnescapeHTML(t)
	return cleanSpaces(t)
}

func cleanSpaces(text string) string {
	if text == "" {
		return ""
	}
	t := strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u00a0", " ").Replace(text)
	t = blankRunRe.ReplaceAllString(t, " ")
	t = lineEdgesRe.ReplaceAllString(t, "\n")
	t = emptyLinesRe.ReplaceAllString(t, "\n\n")
	return strings.TrimSpace(t)
}

func internalDateUTC(rawMillis string) string {
	ms, err := strconv.ParseInt(strings.TrimSpace(rawMillis), 10, 64)
	if err != nil {
		ms = 0
	}
	return core.ToUTCISO(time.UnixMilli(ms).UTC())
}

func parseMessage(raw gmailMessage, ownerAddresses []string, fetch partFetcher) (core.SourceMessage, error) {
	headers := headerMap(raw.Payload)
	var author core.SourcePerson
	if from := parseAddresses(headers["from"]); len(from) > 0 {
		author = from[0]
	}
	recipients := collectRecipients(headers)
	text, files, images, err := bodyAndFiles(raw.Payload, fetch)
	if err != nil {
		return core.SourceMessage{}, err
	}
	body := text
	if body == "" && raw.Snippet != "" {
		body = core.UnescapeHTML(raw.Snippet)
	}
	body = wire.TruncateRunes(body, core.SourceBodyMaxRunes)
	icalUID, meetingType := inlineICal(raw.Payload)
	facts := mailFacts(raw, meetingType)
	fromOwner := slices.Contains(raw.LabelIDs, "SENT") ||
		(author.Mail != "" && slices.Contains(ownerAddresses, author.Mail))

	return core.SourceMessage{
		ChannelRef:        cmp.Or(raw.ThreadID, raw.ID),
		Ref:               raw.ID,
		ConversationRef:   raw.ThreadID,
		InternetMessageID: strings.TrimSpace(headers["message-id"]),
		ReplyToRef:        facts.InReplyTo,
		MailFacts:         facts,
		Author:            author,
		FromOwner:         fromOwner,
		ReceivedAt:        internalDateUTC(raw.InternalDate),
		Subject:           strings.TrimSpace(wire.DecodeHeader(headers["subject"])),
		Body:              body,
		HasAttachments:    len(files)+len(images) > 0,
		Attachments:       files,
		Images:            images,
		Recipients:        recipients,
		SourceClass:       sourceClass(raw.LabelIDs),
		ICalUID:           icalUID,
		MeetingType:       meetingType,
	}, nil
}

func collectRecipients(headers map[string]string) []core.SourceRecipient {
	recipients := []core.SourceRecipient{}
	seen := map[core.SourceRecipient]bool{}
	for _, role := range []string{"to", "cc"} {
		for _, person := range parseAddresses(headers[role]) {
			key := core.SourceRecipient{Role: role, Mail: person.Mail}
			if seen[key] {
				continue
			}
			seen[key] = true
			recipients = append(recipients, core.SourceRecipient{
				Name: person.Name,
				Mail: person.Mail,
				Role: role,
			})
		}
	}
	return recipients
}

// inlineICal extracts the first VEVENT UID and METHOD from inline text/calendar parts without fetching external parts.
func inlineICal(payload *gmailPart) (uid, meetingType string) {
	for _, part := range leafParts(payload) {
		if !strings.EqualFold(part.MimeType, "text/calendar") || part.Body == nil || part.Body.Data == "" {
			continue
		}
		raw, err := decodeBase64URL(part.Body.Data)
		if err != nil {
			continue
		}
		u, m := extractICal(wire.DecodeCharset(raw, partCharset(part)))
		if u != "" {
			return u, m
		}
		if uid == "" && meetingType == "" {
			uid, meetingType = u, m
		}
	}
	return uid, meetingType
}

func extractICal(ics string) (uid, meetingType string) {
	if ics == "" {
		return "", ""
	}
	unfolded := icalFoldRe.ReplaceAllString(ics, "")
	inEvent, inAlarm := false, false
	for _, rawLine := range icalBreakRe.Split(unfolded, -1) {
		line := strings.TrimSpace(rawLine)
		switch strings.ToUpper(line) {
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
		propPart, val, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		prop, _, _ := strings.Cut(propPart, ";")
		prop = strings.ToUpper(strings.TrimSpace(prop))
		val = strings.TrimSpace(val)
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

func channelFromMessage(message core.SourceMessage) core.SourceChannel {
	members := []core.SourcePerson{}
	seen := map[string]bool{}
	add := func(name, address string) {
		if address == "" || seen[address] {
			return
		}
		seen[address] = true
		members = append(members, core.SourcePerson{Name: name, Mail: address})
	}
	add(message.Author.Name, message.Author.Mail)
	for _, r := range message.Recipients {
		add(r.Name, r.Mail)
	}
	return core.SourceChannel{
		Ref:     message.ChannelRef,
		Type:    core.ChannelMail,
		Title:   message.Subject,
		Members: members,
	}
}

func instant(text string) time.Time {
	parsed, err := core.ParseUTC(text)
	if err != nil {
		return time.Unix(0, 0).UTC()
	}
	return parsed
}
