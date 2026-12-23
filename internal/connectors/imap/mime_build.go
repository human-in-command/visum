// Pure RFC-5322 and MIME message construction, Bcc header stripping, and defense-in-depth read-back verification.

package imap

import (
	"bytes"
	"encoding/base64"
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
	"sync/atomic"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

var messageIDCounter atomic.Uint64

var reHeaderEnd = regexp.MustCompile(`\r?\n(?:\r?\n)`)

// BuildMIMEInput holds the fields required to construct an RFC-5322/MIME email.
type BuildMIMEInput struct {
	From         string
	To           []string
	Cc           []string
	Bcc          []string
	Subject      string
	HTMLBody     string
	Files        []core.OutgoingFile
	ExtraHeaders map[string]string
	Date         time.Time
}

// ParsedMIME holds the verified fields read back from a constructed RFC-5322 message.
type ParsedMIME struct {
	To        []string
	Cc        []string
	Bcc       []string
	Subject   string
	Files     []core.MailFile
	MessageID string
}

func sanitizeHeaderValue(v string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' {
			return ' '
		}
		return r
	}, v)
}

func makeMessageID(fromAddr string, now time.Time) string {
	domain := "visum.local"
	if at := strings.IndexByte(fromAddr, '@'); at >= 0 {
		if d := strings.TrimSpace(fromAddr[at+1:]); d != "" {
			domain = d
		}
	}
	seq := messageIDCounter.Add(1)
	return fmt.Sprintf("<visum.%d.%d@%s>", now.UTC().UnixNano(), seq, domain)
}

func writeHeader(buf *bytes.Buffer, key, value string) {
	buf.WriteString(key)
	buf.WriteString(": ")
	buf.WriteString(sanitizeHeaderValue(value))
	buf.WriteString("\r\n")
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

func writeAlternativeBody(w *multipart.Writer, plainText, htmlBody string) error {
	plainBytes, err := encodeQuotedPrintable(plainText)
	if err != nil {
		return err
	}
	plainHeader := textproto.MIMEHeader{
		"Content-Type":              {`text/plain; charset="utf-8"`},
		"Content-Transfer-Encoding": {"quoted-printable"},
	}
	plainPart, err := w.CreatePart(plainHeader)
	if err != nil {
		return err
	}
	if _, err := plainPart.Write(plainBytes); err != nil {
		return err
	}
	if htmlBody != "" {
		htmlBytes, err := encodeQuotedPrintable(htmlBody)
		if err != nil {
			return err
		}
		htmlHeader := textproto.MIMEHeader{
			"Content-Type":              {`text/html; charset="utf-8"`},
			"Content-Transfer-Encoding": {"quoted-printable"},
		}
		htmlPart, err := w.CreatePart(htmlHeader)
		if err != nil {
			return err
		}
		if _, err := htmlPart.Write(htmlBytes); err != nil {
			return err
		}
	}
	return nil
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

func safeParamValue(name string) string {
	cleaned := strings.ReplaceAll(sanitizeHeaderValue(name), `"`, "_")
	return mime.QEncoding.Encode("utf-8", cleaned)
}

func splitMIMEType(raw string) (string, string) {
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil || mediaType == "" {
		return "application", "octet-stream"
	}
	parts := strings.SplitN(strings.ToLower(mediaType), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "application", "octet-stream"
	}
	return parts[0], parts[1]
}

// BuildMIME builds an RFC-5322/MIME email (multipart/alternative, wrapped in multipart/mixed when files are attached).
// Bcc is written as a Bcc header for Drafts/Sent copies and must be stripped via StripBccHeader before SMTP DATA.
func BuildMIME(in BuildMIMEInput) ([]byte, error) {
	var buf bytes.Buffer
	writeMIMEHeaders(&buf, in)
	plainText := HTMLToText(in.HTMLBody)
	if len(in.Files) == 0 {
		if err := writeAlternativeOnly(&buf, plainText, in.HTMLBody); err != nil {
			return nil, err
		}
		return normalizeCRLF(buf.Bytes()), nil
	}
	if err := writeMixedBody(&buf, plainText, in.HTMLBody, in.Files); err != nil {
		return nil, err
	}
	return normalizeCRLF(buf.Bytes()), nil
}

func writeMIMEHeaders(buf *bytes.Buffer, in BuildMIMEInput) {
	writeHeader(buf, "From", in.From)
	writeHeader(buf, "To", strings.Join(in.To, ", "))
	if len(in.Cc) > 0 {
		writeHeader(buf, "Cc", strings.Join(in.Cc, ", "))
	}
	if len(in.Bcc) > 0 {
		writeHeader(buf, "Bcc", strings.Join(in.Bcc, ", "))
	}
	writeHeader(buf, "Subject", mime.QEncoding.Encode("utf-8", sanitizeHeaderValue(in.Subject)))
	writeHeader(buf, "Date", in.Date.UTC().Format(time.RFC1123Z))
	writeHeader(buf, "Message-ID", makeMessageID(in.From, in.Date))
	writeHeader(buf, "MIME-Version", "1.0")
	for _, k := range slices.Sorted(maps.Keys(in.ExtraHeaders)) {
		v := in.ExtraHeaders[k]
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			writeHeader(buf, textproto.CanonicalMIMEHeaderKey(k), v)
		}
	}
}

func writeAlternativeOnly(buf *bytes.Buffer, plainText, htmlBody string) error {
	altWriter := multipart.NewWriter(buf)
	writeHeader(buf, "Content-Type", fmt.Sprintf(`multipart/alternative; boundary="%s"`, altWriter.Boundary()))
	buf.WriteString("\r\n")
	if err := writeAlternativeBody(altWriter, plainText, htmlBody); err != nil {
		return err
	}
	return altWriter.Close()
}

func writeMixedBody(buf *bytes.Buffer, plainText, htmlBody string, files []core.OutgoingFile) error {
	mixedWriter := multipart.NewWriter(buf)
	writeHeader(buf, "Content-Type", fmt.Sprintf(`multipart/mixed; boundary="%s"`, mixedWriter.Boundary()))
	buf.WriteString("\r\n")

	var altBuf bytes.Buffer
	altWriter := multipart.NewWriter(&altBuf)
	if err := writeAlternativeBody(altWriter, plainText, htmlBody); err != nil {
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
	for _, file := range files {
		if err := writeAttachmentPart(mixedWriter, file); err != nil {
			return err
		}
	}
	return mixedWriter.Close()
}

func writeAttachmentPart(mixedWriter *multipart.Writer, file core.OutgoingFile) error {
	maintype, subtype := splitMIMEType(file.Type)
	encodedName := safeParamValue(file.Name)
	filePart, err := mixedWriter.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {fmt.Sprintf(`%s/%s; name="%s"`, maintype, subtype, encodedName)},
		"Content-Transfer-Encoding": {"base64"},
		"Content-Disposition":       {fmt.Sprintf(`attachment; filename="%s"`, encodedName)},
	})
	if err != nil {
		return err
	}
	return writeWrappedBase64(filePart, file.Content)
}

// normalizeCRLF converts multipart.Writer's bare LF line endings in MIME headers/boundaries to RFC-5322 CRLF.
func normalizeCRLF(raw []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(raw) + 64)
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\n' && (i == 0 || raw[i-1] != '\r') {
			out.WriteString("\r\n")
			continue
		}
		out.WriteByte(raw[i])
	}
	return out.Bytes()
}

// StripBccHeader removes the Bcc header (and its folded continuation lines) from raw RFC-5322 bytes for SMTP DATA.
func StripBccHeader(raw []byte) []byte {
	loc := reHeaderEnd.FindIndex(raw)
	var headers, body []byte
	if loc != nil {
		// Split right after the line break ending the last header line, keeping the blank separator line with body.
		sepStart := loc[0] + 1
		if raw[loc[0]] == '\r' {
			sepStart = loc[0] + 2
		}
		headers, body = raw[:sepStart], raw[sepStart:]
	} else {
		headers = raw
	}
	var kept bytes.Buffer
	inBcc := false
	for len(headers) > 0 {
		idx := bytes.IndexByte(headers, '\n')
		var line []byte
		if idx < 0 {
			line = headers
			headers = nil
		} else {
			line = headers[:idx+1]
			headers = headers[idx+1:]
		}
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') && inBcc {
			continue
		}
		inBcc = len(line) >= 4 && strings.EqualFold(string(line[:4]), "bcc:")
		if !inBcc {
			kept.Write(line)
		}
	}
	kept.Write(body)
	return kept.Bytes()
}

// ReadBackMIME parses an RFC-5322 payload back in memory for defense-in-depth verification before sending.
func ReadBackMIME(raw []byte) (ParsedMIME, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return ParsedMIME{}, fmt.Errorf("read back mime: %w", err)
	}
	bodyBytes, err := io.ReadAll(msg.Body)
	if err != nil {
		return ParsedMIME{}, fmt.Errorf("read back mime body: %w", err)
	}
	extracted := extractMIMEParts(
		msg.Header.Get("Content-Type"),
		msg.Header.Get("Content-Disposition"),
		msg.Header.Get("Content-Transfer-Encoding"),
		bodyBytes,
		false,
	)
	toList := addressMails(parseAddressList(msg.Header.Get("To")))
	ccList := addressMails(parseAddressList(msg.Header.Get("Cc")))
	bccList := addressMails(parseAddressList(msg.Header.Get("Bcc")))
	files := make([]core.MailFile, len(extracted.files))
	for i, f := range extracted.files {
		files[i] = core.MailFile{Name: f.Name, Size: f.Size}
	}
	return ParsedMIME{
		To:        toList,
		Cc:        ccList,
		Bcc:       bccList,
		Subject:   strings.TrimSpace(wire.DecodeHeader(msg.Header.Get("Subject"))),
		Files:     files,
		MessageID: strings.TrimSpace(msg.Header.Get("Message-ID")),
	}, nil
}

func addressMails(list []core.SourceRecipient) []string {
	out := make([]string, len(list))
	for i, r := range list {
		out[i] = r.Mail
	}
	return out
}

// ForwardCitationHTML formats the short forwarded-message header block matching the Python connector.
func ForwardCitationHTML(orig core.SourceMessage) string {
	author := orig.Author.Name
	if author == "" {
		author = orig.Author.Mail
	}
	body := strings.ReplaceAll(html.EscapeString(orig.Body), "\n", "<br>")
	return fmt.Sprintf(
		"<br><br>---------- Forwarded message ----------<br>From: %s<br>Date: %s<br>Subject: %s<br><br>%s",
		html.EscapeString(author),
		html.EscapeString(orig.ReceivedAt),
		html.EscapeString(orig.Subject),
		body,
	)
}
