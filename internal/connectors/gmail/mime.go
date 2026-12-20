// Pure outgoing MIME construction, read-back parsing, thread matching, and forward citation formatting for Gmail
// (ported from `assistant/connecteurs/gmail/analyse.py`). Zero network, zero filesystem, and zero clock access.

package gmail

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

var bareSubjectPrefixRe = regexp.MustCompile("(?i)^(\\s*(?:re|tr|fw|fwd|r\u00e9f|r\u00e9p)\\s*:)+")

type outgoingMIMEInput struct {
	To           []string
	Cc           []string
	Bcc          []string
	Subject      string
	HTMLBody     string
	Files        []core.OutgoingFile
	ExtraHeaders map[string]string
}

type parsedDraftMIME struct {
	To      []string
	Cc      []string
	Bcc     []string
	Subject string
	Files   []core.MailFile
	Images  []core.MailFile
}

// sameThread reports whether replySubject matches originalSubject once reply/forward prefixes are stripped.
func sameThread(replySubject, originalSubject string) bool {
	return strings.EqualFold(bareSubject(replySubject), bareSubject(originalSubject))
}

func bareSubject(subject string) string {
	return strings.TrimSpace(bareSubjectPrefixRe.ReplaceAllString(subject, ""))
}

// forwardCitation formats the escaped plain-text quote block appended to forwarded messages.
func forwardCitation(raw gmailMessage, plainText string, tr *core.Translator) string {
	h := headerMap(raw.Payload)
	lines := []string{tr.T("msg.gmail_analyse.forwarded")}
	for _, key := range []string{"from", "date", "subject", "to", "cc"} {
		if val := h[key]; val != "" {
			lines = append(lines, tr.T(
				"msg.gmail_analyse.fwd_line",
				core.StringParam("label", tr.T("msg.gmail_analyse.fwd_"+key)),
				core.StringParam("value", wire.DecodeHeader(val)),
			))
		}
	}
	escapedLines := make([]string, len(lines))
	for i, line := range lines {
		escapedLines[i] = html.EscapeString(line)
	}
	quotedBody := strings.ReplaceAll(html.EscapeString(plainText), "\n", "<br>")
	return "<br><div>" + strings.Join(escapedLines, "<br>") + "<br><br>" + quotedBody + "</div>"
}

func buildOutgoingMIME(in outgoingMIMEInput, tr *core.Translator) ([]byte, error) {
	if err := validateMIMEHeaders(in, tr); err != nil {
		return nil, err
	}
	inlineImages, attachments, err := splitOutgoingFiles(in.Files, tr)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	writeOutgoingHeaders(&buf, in)
	plainText := htmlToPlainText(in.HTMLBody)
	if plainText == "" {
		plainText = " "
	}
	if len(attachments) == 0 {
		altWriter := multipart.NewWriter(&buf)
		writeHeaderLine(&buf, "Content-Type", fmt.Sprintf(`multipart/alternative; boundary="%s"`, altWriter.Boundary()))
		buf.WriteString("\r\n")
		if err := writeAlternativePart(altWriter, plainText, in.HTMLBody, inlineImages); err != nil {
			return nil, err
		}
		if err := altWriter.Close(); err != nil {
			return nil, err
		}
		return normalizeCRLF(buf.Bytes()), nil
	}
	if err := writeMixedMIME(&buf, plainText, in.HTMLBody, inlineImages, attachments); err != nil {
		return nil, err
	}
	return normalizeCRLF(buf.Bytes()), nil
}

func validateMIMEHeaders(in outgoingMIMEInput, tr *core.Translator) error {
	check := func(name, value string) error {
		if strings.ContainsAny(value, "\r\n") {
			detail := tr.T("msg.gmail_analyse.header_newline", core.StringParam("name", name))
			return &core.ConnectorError{
				Code:   core.CodeExternal,
				Reason: tr.T("msg.gmail_connecteur.message_not_buildable", core.StringParam("detail", detail)),
			}
		}
		return nil
	}
	for _, pair := range []struct{ name, value string }{
		{"To", strings.Join(in.To, ", ")},
		{"Cc", strings.Join(in.Cc, ", ")},
		{"Bcc", strings.Join(in.Bcc, ", ")},
		{"Subject", in.Subject},
	} {
		if err := check(pair.name, pair.value); err != nil {
			return err
		}
	}
	for _, k := range slices.Sorted(maps.Keys(in.ExtraHeaders)) {
		if err := check(k, in.ExtraHeaders[k]); err != nil {
			return err
		}
	}
	return nil
}

func splitOutgoingFiles(files []core.OutgoingFile, tr *core.Translator) (images, attachments []core.OutgoingFile, err error) {
	for _, f := range files {
		if f.ContentID != "" {
			mainType, subType, ok := strings.Cut(strings.ToLower(strings.TrimSpace(f.Type)), "/")
			if !ok || mainType != "image" || subType == "" || strings.ContainsAny(subType, "; \t\r\n") {
				detail := tr.T("msg.gmail_analyse.inline_not_image", core.StringParam("name", f.Name))
				return nil, nil, &core.ConnectorError{
					Code:   core.CodeExternal,
					Reason: tr.T("msg.gmail_connecteur.message_not_buildable", core.StringParam("detail", detail)),
				}
			}
			images = append(images, f)
			continue
		}
		attachments = append(attachments, f)
	}
	return images, attachments, nil
}

func writeOutgoingHeaders(buf *bytes.Buffer, in outgoingMIMEInput) {
	writeHeaderLine(buf, "To", strings.Join(in.To, ", "))
	if len(in.Cc) > 0 {
		writeHeaderLine(buf, "Cc", strings.Join(in.Cc, ", "))
	}
	if len(in.Bcc) > 0 {
		writeHeaderLine(buf, "Bcc", strings.Join(in.Bcc, ", "))
	}
	if in.Subject != "" {
		writeHeaderLine(buf, "Subject", mime.QEncoding.Encode("utf-8", in.Subject))
	}
	for _, k := range slices.Sorted(maps.Keys(in.ExtraHeaders)) {
		if v := in.ExtraHeaders[k]; v != "" {
			writeHeaderLine(buf, textproto.CanonicalMIMEHeaderKey(k), v)
		}
	}
	writeHeaderLine(buf, "MIME-Version", "1.0")
}

func writeHeaderLine(buf *bytes.Buffer, name, value string) {
	buf.WriteString(name)
	buf.WriteString(": ")
	buf.WriteString(value)
	buf.WriteString("\r\n")
}

func writeMixedMIME(buf *bytes.Buffer, plainText, htmlBody string, images, attachments []core.OutgoingFile) error {
	mixedWriter := multipart.NewWriter(buf)
	writeHeaderLine(buf, "Content-Type", fmt.Sprintf(`multipart/mixed; boundary="%s"`, mixedWriter.Boundary()))
	buf.WriteString("\r\n")

	var altBuf bytes.Buffer
	altWriter := multipart.NewWriter(&altBuf)
	if err := writeAlternativePart(altWriter, plainText, htmlBody, images); err != nil {
		return err
	}
	if err := altWriter.Close(); err != nil {
		return err
	}
	altPart, err := mixedWriter.CreatePart(textproto.MIMEHeader{
		"Content-Type": {fmt.Sprintf(`multipart/alternative; boundary="%s"`, altWriter.Boundary())},
	})
	if err != nil {
		return err
	}
	if _, err := altPart.Write(altBuf.Bytes()); err != nil {
		return err
	}
	for _, att := range attachments {
		if err := writeAttachmentMIME(mixedWriter, att); err != nil {
			return err
		}
	}
	return mixedWriter.Close()
}

func writeAlternativePart(w *multipart.Writer, plainText, htmlBody string, images []core.OutgoingFile) error {
	if err := writeTextPart(w, "text/plain", plainText); err != nil {
		return err
	}
	if len(images) == 0 {
		return writeTextPart(w, "text/html", htmlBody)
	}
	var relBuf bytes.Buffer
	relWriter := multipart.NewWriter(&relBuf)
	if err := writeTextPart(relWriter, "text/html", htmlBody); err != nil {
		return err
	}
	for _, img := range images {
		if err := writeInlineImageMIME(relWriter, img); err != nil {
			return err
		}
	}
	if err := relWriter.Close(); err != nil {
		return err
	}
	relPart, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Type": {fmt.Sprintf(`multipart/related; boundary="%s"`, relWriter.Boundary())},
	})
	if err != nil {
		return err
	}
	_, err = relPart.Write(relBuf.Bytes())
	return err
}

func writeTextPart(w *multipart.Writer, mediaType, content string) error {
	encoded, err := encodeQuotedPrintable(content)
	if err != nil {
		return err
	}
	part, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {mediaType + `; charset="utf-8"`},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return err
	}
	_, err = part.Write(encoded)
	return err
}

func writeInlineImageMIME(w *multipart.Writer, img core.OutgoingFile) error {
	mainType, subType, _ := strings.Cut(strings.ToLower(strings.TrimSpace(img.Type)), "/")
	cid := strings.Trim(strings.Map(noLineBreaks, img.ContentID), "<>")
	header := textproto.MIMEHeader{
		"Content-Type":              {mainType + "/" + subType},
		"Content-Transfer-Encoding": {"base64"},
		"Content-ID":                {"<" + cid + ">"},
		"Content-Disposition":       {"inline"},
	}
	if img.Name != "" {
		encodedName := encodeMIMEFilename(img.Name)
		header.Set("Content-Type", fmt.Sprintf(`%s/%s; name="%s"`, mainType, subType, encodedName))
		header.Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, encodedName))
	}
	part, err := w.CreatePart(header)
	if err != nil {
		return err
	}
	return writeWrappedBase64(part, img.Content)
}

func writeAttachmentMIME(w *multipart.Writer, att core.OutgoingFile) error {
	mainType, subType, ok := strings.Cut(strings.ToLower(strings.TrimSpace(att.Type)), "/")
	if !ok || subType == "" || mainType == "message" || mainType == "multipart" || mainType == "text" ||
		strings.ContainsAny(mainType+subType, "; \t\r\n") {
		mainType, subType = "application", "octet-stream"
	}
	encodedName := encodeMIMEFilename(att.Name)
	part, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {fmt.Sprintf(`%s/%s; name="%s"`, mainType, subType, encodedName)},
		"Content-Transfer-Encoding": {"base64"},
		"Content-Disposition":       {fmt.Sprintf(`attachment; filename="%s"`, encodedName)},
	})
	if err != nil {
		return err
	}
	return writeWrappedBase64(part, att.Content)
}

func encodeMIMEFilename(name string) string {
	cleaned := strings.ReplaceAll(strings.Map(noLineBreaks, name), `"`, "_")
	return mime.QEncoding.Encode("utf-8", cleaned)
}

func noLineBreaks(r rune) rune {
	if r == '\r' || r == '\n' {
		return ' '
	}
	return r
}

func encodeQuotedPrintable(text string) ([]byte, error) {
	var buf bytes.Buffer
	qw := quotedprintable.NewWriter(&buf)
	if _, err := io.WriteString(qw, text); err != nil {
		return nil, err
	}
	if err := qw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeWrappedBase64(w io.Writer, data []byte) error {
	encoded := base64.StdEncoding.EncodeToString(data)
	for i := 0; i < len(encoded); i += 76 {
		end := min(i+76, len(encoded))
		if _, err := io.WriteString(w, encoded[i:end]+"\r\n"); err != nil {
			return err
		}
	}
	return nil
}

func normalizeCRLF(raw []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(raw) + 64)
	for i, b := range raw {
		if b == '\n' && (i == 0 || raw[i-1] != '\r') {
			out.WriteString("\r\n")
			continue
		}
		out.WriteByte(b)
	}
	return out.Bytes()
}

// parseDraftMIME parses raw RFC-5322 bytes read back from a Gmail draft for pre-send verification.
func parseDraftMIME(raw []byte) (parsedDraftMIME, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return parsedDraftMIME{}, fmt.Errorf("read draft mime: %w", err)
	}
	body, err := io.ReadAll(msg.Body)
	if err != nil {
		return parsedDraftMIME{}, fmt.Errorf("read draft mime body: %w", err)
	}
	out := parsedDraftMIME{
		To:      parseDraftAddresses(msg.Header["To"]),
		Cc:      parseDraftAddresses(msg.Header["Cc"]),
		Bcc:     parseDraftAddresses(msg.Header["Bcc"]),
		Subject: wire.DecodeHeader(msg.Header.Get("Subject")),
		Files:   []core.MailFile{},
		Images:  []core.MailFile{},
	}
	walkDraftParts(
		msg.Header.Get("Content-Type"),
		msg.Header.Get("Content-Disposition"),
		msg.Header.Get("Content-Transfer-Encoding"),
		msg.Header.Get("Content-ID"),
		body,
		&out,
	)
	return out, nil
}

func parseDraftAddresses(values []string) []string {
	out := []string{}
	parser := mail.AddressParser{WordDecoder: &wire.HeaderWords}
	for _, raw := range values {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if parsed, err := parser.ParseList(trimmed); err == nil {
			for _, addr := range parsed {
				if mailAddr := strings.ToLower(strings.TrimSpace(addr.Address)); mailAddr != "" {
					out = append(out, mailAddr)
				}
			}
			continue
		}
		for _, chunk := range splitAddressChunks(trimmed) {
			part := strings.TrimSpace(chunk)
			if part == "" {
				continue
			}
			if addr, err := parser.Parse(part); err == nil {
				if mailAddr := strings.ToLower(strings.TrimSpace(addr.Address)); mailAddr != "" {
					out = append(out, mailAddr)
				}
			} else {
				out = append(out, strings.ToLower(part))
			}
		}
	}
	return out
}

func walkDraftParts(ct, cd, cte, contentID string, raw []byte, out *parsedDraftMIME) {
	mediaType, params, err := mime.ParseMediaType(ct)
	if (err != nil && !errors.Is(err, mime.ErrInvalidMediaParameter)) || mediaType == "" {
		mediaType = "text/plain"
		params = map[string]string{}
	}
	mediaType = strings.ToLower(mediaType)
	if strings.HasPrefix(mediaType, "multipart/") && params["boundary"] != "" {
		reader := multipart.NewReader(bytes.NewReader(raw), params["boundary"])
		for {
			part, nextErr := reader.NextPart()
			if nextErr != nil {
				return
			}
			partBytes, readErr := readPartAndClose(part)
			if readErr != nil {
				continue
			}
			partCT := part.Header.Get("Content-Type")
			if partCT == "" && mediaType == "multipart/digest" {
				partCT = "message/rfc822"
			}
			walkDraftParts(
				partCT,
				part.Header.Get("Content-Disposition"),
				part.Header.Get("Content-Transfer-Encoding"),
				part.Header.Get("Content-ID"),
				partBytes,
				out,
			)
		}
	}
	decoded := wire.DecodeTransfer(raw, cte)
	dispType, dispParams, _ := mime.ParseMediaType(cd)
	filename := wire.PartFileName(dispParams["filename"], params["name"])
	cid := strings.Trim(strings.TrimSpace(contentID), "<>")
	if cid != "" && strings.EqualFold(dispType, "inline") {
		out.Images = append(out.Images, core.MailFile{ContentID: cid, Name: filename, Size: int64(len(decoded))})
		return
	}
	if filename != "" {
		out.Files = append(out.Files, core.MailFile{Name: filename, Size: int64(len(decoded))})
	}
}

func readPartAndClose(part *multipart.Part) ([]byte, error) {
	defer func() { _ = part.Close() }()
	return io.ReadAll(part)
}
