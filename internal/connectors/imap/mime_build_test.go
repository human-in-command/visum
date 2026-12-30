package imap

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

type mimeTestPart struct {
	header textproto.MIMEHeader
	body   []byte
}

func mustBuildMIME(t *testing.T, in BuildMIMEInput) []byte {
	t.Helper()
	raw, err := BuildMIME(in)
	if err != nil {
		t.Fatalf("BuildMIME: %v", err)
	}
	return raw
}

func mustReadMessage(t *testing.T, raw []byte) (mail.Header, []byte) {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	body, err := io.ReadAll(msg.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return msg.Header, body
}

func mustSplitParts(t *testing.T, contentType, wantType string, body []byte) []mimeTestPart {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != wantType {
		t.Fatalf("content type = %q (err %v), want %q", contentType, err, wantType)
	}
	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	var parts []mimeTestPart
	for {
		part, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			return parts
		}
		if err != nil {
			t.Fatalf("NextRawPart: %v", err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			t.Fatalf("read part: %v", err)
		}
		parts = append(parts, mimeTestPart{header: part.Header, body: data})
	}
}

func sampleMIMEInput() BuildMIMEInput {
	return BuildMIMEInput{
		From:     "owner@company.example",
		To:       []string{"alice@example.com", "bruno@example.com"},
		Cc:       []string{"carol@example.com"},
		Bcc:      []string{"hidden@example.com"},
		Subject:  "Point d'étape",
		HTMLBody: "<p>Bonjour à tous,</p><p>Ligne <b>deux</b></p>",
		Date:     time.Date(2026, 1, 15, 10, 30, 0, 0, time.FixedZone("CET", 3600)),
	}
}

func TestSanitizeHeaderValue(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"empty", "", ""},
		{"ascii", "plain value", "plain value"},
		{"utf8", "Élodie 日本", "Élodie 日本"},
		{"carriage return", "a\rb", "a b"},
		{"line feed", "a\nb", "a b"},
		{"crlf injection", "a\r\nBcc: x@example.com", "a  Bcc: x@example.com"},
		{"tab kept", "a\tb", "a\tb"},
		{"quotes and backslash kept", `a"b\c`, `a"b\c`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeHeaderValue(tc.in); got != tc.want {
				t.Errorf("sanitizeHeaderValue(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSafeParamValue(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"empty", "", ""},
		{"ascii", "report 2026.pdf", "report 2026.pdf"},
		{"quotes", `a"b".txt`, "a_b_.txt"},
		{"line breaks", "a\r\nb.txt", "a  b.txt"},
		{"utf8", "é.txt", "=?utf-8?q?=C3=A9.txt?="},
		{"control character", "a\x00b", "=?utf-8?q?a=00b?="},
		{"backslash", `a\b.txt`, `a\\b.txt`},
		{"trailing backslash", `trail\`, `trail\\`},
		{"utf8 and backslash", `é\`, `=?utf-8?q?=C3=A9\\?=`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := safeParamValue(tc.in); got != tc.want {
				t.Errorf("safeParamValue(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSplitMIMEType(t *testing.T) {
	const fallback = "application/octet-stream"
	for _, tc := range []struct{ name, in, want string }{
		{"valid", "text/plain", "text/plain"},
		{"uppercase and spaces", "  Application/PDF  ", "application/pdf"},
		{"parameters dropped", "text/csv; charset=utf-8", "text/csv"},
		{"empty", "", fallback},
		{"no subtype", "text", fallback},
		{"empty subtype", "text/", fallback},
		{"empty main type", "/plain", fallback},
		{"extra slash", "a/b/c", fallback},
		{"broken parameter", "text/plain; broken", fallback},
		{"header injection", "text/plain\r\nX-Evil: 1", fallback},
		{"quote", `text/pl"ain`, fallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			maintype, subtype := splitMIMEType(tc.in)
			if got := maintype + "/" + subtype; got != tc.want {
				t.Errorf("splitMIMEType(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestMakeMessageID(t *testing.T) {
	now := time.Date(2026, 1, 15, 9, 30, 0, 0, time.UTC)
	shape := regexp.MustCompile(`^<visum\.\d+\.\d+@([^<>@\s]+)>$`)
	for _, tc := range []struct{ name, from, domain string }{
		{"address", "owner@company.example", "company.example"},
		{"trailing space", "owner@company.example  ", "company.example"},
		{"no at sign", "owner", "visum.local"},
		{"blank domain", "owner@   ", "visum.local"},
		{"empty", "", "visum.local"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, second := makeMessageID(tc.from, now), makeMessageID(tc.from, now)
			match := shape.FindStringSubmatch(first)
			if match == nil || match[1] != tc.domain {
				t.Errorf("makeMessageID(%q) = %q, want domain %q", tc.from, first, tc.domain)
			}
			if first == second {
				t.Errorf("two calls returned the same id %q", first)
			}
		})
	}
}

func TestStripBccHeader(t *testing.T) {
	const head, tail = "To: a@example.com\r\n", "Subject: s\r\n\r\nbody\r\n"
	for _, tc := range []struct{ name, in, want string }{
		{"single line", head + "Bcc: h@example.com\r\n" + tail, head + tail},
		{"lowercase", head + "bcc: h@example.com\r\n" + tail, head + tail},
		{"uppercase", head + "BCC: h@example.com\r\n" + tail, head + tail},
		{"folded with space and tab", head + "Bcc: h@example.com,\r\n i@example.com,\r\n\tj@example.com\r\n" + tail, head + tail},
		{"repeated", "Bcc: h@example.com\r\n" + head + "Bcc: i@example.com\r\n" + tail, head + tail},
		{"last header", head + "Bcc: h@example.com\r\n\r\nbody", head + "\r\nbody"},
		{"bare line feeds", "To: a\nBcc: h\n i\nCc: c\n\nbody\n", "To: a\nCc: c\n\nbody\n"},
		{"no body separator", head + "Bcc: h@example.com", head},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(StripBccHeader([]byte(tc.in))); got != tc.want {
				t.Errorf("StripBccHeader(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestStripBccHeaderKeepsEverythingElse(t *testing.T) {
	for _, tc := range []struct{ name, in string }{
		{"empty", ""},
		{"other headers", "To: a\r\nCc: c\r\nSubject: s\r\n\r\nbody"},
		{"folded subject", "Subject: a\r\n folded\r\n\tagain\r\n\r\nbody"},
		{"bcc in body", "To: a\r\n\r\nBcc: quoted@example.com\r\n folded\r\n"},
		{"bcc after body blank line", "To: a\r\n\r\ntext\r\n\r\nBcc: quoted@example.com\r\n"},
		{"similar header name", "X-Bcc: kept\r\nSubject: Bcc: kept\r\n\r\nbody"},
		{"short line", "a\r\nbcc\r\n\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(StripBccHeader([]byte(tc.in))); got != tc.in {
				t.Errorf("StripBccHeader changed %q into %q", tc.in, got)
			}
		})
	}
}

func TestBuildMIMEHeaders(t *testing.T) {
	in := sampleMIMEInput()
	in.ExtraHeaders = map[string]string{
		"in-reply-to": "<m1@example.com>",
		"references":  "<m0@example.com> <m1@example.com>",
		"X-Empty":     "   ",
		"  ":          "ignored",
	}
	raw := mustBuildMIME(t, in)
	header, _ := mustReadMessage(t, raw)
	for key, want := range map[string]string{
		"From":         "owner@company.example",
		"To":           "alice@example.com, bruno@example.com",
		"Cc":           "carol@example.com",
		"Bcc":          "hidden@example.com",
		"Date":         "Thu, 15 Jan 2026 09:30:00 +0000",
		"Mime-Version": "1.0",
		"In-Reply-To":  "<m1@example.com>",
		"References":   "<m0@example.com> <m1@example.com>",
		"X-Empty":      "",
	} {
		if got := header.Get(key); got != want {
			t.Errorf("header %s = %q, want %q", key, got, want)
		}
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(header.Get("Subject"))
	if err != nil || subject != in.Subject {
		t.Errorf("subject = %q (err %v), want %q", subject, err, in.Subject)
	}
	if id := header.Get("Message-ID"); !strings.HasSuffix(id, "@company.example>") {
		t.Errorf("Message-ID = %q", id)
	}
}

func TestBuildMIMEOmitsEmptyCopyHeaders(t *testing.T) {
	in := sampleMIMEInput()
	in.Cc, in.Bcc = nil, []string{}
	header, _ := mustReadMessage(t, mustBuildMIME(t, in))
	for _, key := range []string{"Cc", "Bcc", "In-Reply-To", "References"} {
		if _, ok := header[key]; ok {
			t.Errorf("header %s present: %q", key, header.Get(key))
		}
	}
}

func TestBuildMIMEAlternative(t *testing.T) {
	for _, tc := range []struct {
		name, html string
		types      []string
	}{
		{"plain only", "", []string{`text/plain; charset="utf-8"`}},
		{"plain and html", "<p>Café</p>", []string{`text/plain; charset="utf-8"`, `text/html; charset="utf-8"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := sampleMIMEInput()
			in.HTMLBody = tc.html
			header, body := mustReadMessage(t, mustBuildMIME(t, in))
			parts := mustSplitParts(t, header.Get("Content-Type"), "multipart/alternative", body)
			var types []string
			for _, p := range parts {
				types = append(types, p.header.Get("Content-Type"))
				if cte := p.header.Get("Content-Transfer-Encoding"); cte != "quoted-printable" {
					t.Errorf("transfer encoding = %q", cte)
				}
			}
			if !slices.Equal(types, tc.types) {
				t.Errorf("part types = %q, want %q", types, tc.types)
			}
		})
	}
}

func TestBuildMIMEMixedAttachments(t *testing.T) {
	long := bytes.Repeat([]byte{0, 1, 2, 250}, 100)
	in := sampleMIMEInput()
	in.Files = []core.OutgoingFile{
		{Name: "report.pdf", Type: "application/pdf", Content: long},
		{Name: "résumé été.txt", Type: "not a type", Content: []byte("hello")},
	}
	header, body := mustReadMessage(t, mustBuildMIME(t, in))
	parts := mustSplitParts(t, header.Get("Content-Type"), "multipart/mixed", body)
	if len(parts) != 3 {
		t.Fatalf("parts = %d, want 3", len(parts))
	}
	alt := mustSplitParts(t, parts[0].header.Get("Content-Type"), "multipart/alternative", parts[0].body)
	if len(alt) != 2 {
		t.Errorf("alternative parts = %d, want 2", len(alt))
	}
	assertAttachmentPart(t, parts[1], "application/pdf", in.Files[0])
	assertAttachmentPart(t, parts[2], "application/octet-stream", in.Files[1])
}

func assertAttachmentPart(t *testing.T, part mimeTestPart, wantType string, file core.OutgoingFile) {
	t.Helper()
	mediaType, typeParams, err := mime.ParseMediaType(part.header.Get("Content-Type"))
	if err != nil || mediaType != wantType {
		t.Errorf("attachment type = %q (err %v), want %q", mediaType, err, wantType)
	}
	disposition, dispParams, err := mime.ParseMediaType(part.header.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" {
		t.Errorf("disposition = %q (err %v)", disposition, err)
	}
	for _, encoded := range []string{typeParams["name"], dispParams["filename"]} {
		name, err := new(mime.WordDecoder).DecodeHeader(encoded)
		if err != nil || name != file.Name {
			t.Errorf("file name = %q (err %v), want %q", name, err, file.Name)
		}
	}
	for _, line := range strings.Split(string(part.body), "\r\n") {
		if len(line) > 76 {
			t.Errorf("base64 line length = %d", len(line))
		}
	}
	content, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(part.body), "\r\n", ""))
	if err != nil || !bytes.Equal(content, file.Content) {
		t.Errorf("content of %q differs (err %v)", file.Name, err)
	}
}

func TestBuildMIMEUsesCRLFOnly(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []core.OutgoingFile
	}{
		{"alternative", nil},
		{"mixed", []core.OutgoingFile{{Name: "a.txt", Type: "text/plain", Content: []byte("a\nb")}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := sampleMIMEInput()
			in.HTMLBody = "<p>one</p>\n<p>two</p>\r\nthree"
			in.Files = tc.files
			rest := strings.ReplaceAll(string(mustBuildMIME(t, in)), "\r\n", "")
			if strings.ContainsAny(rest, "\r\n") {
				t.Errorf("bare CR or LF left in %q", rest)
			}
		})
	}
}

func TestBuildMIMEBlocksHeaderInjection(t *testing.T) {
	const evil = "\r\nX-Evil: 1\r\n\r\ninjected"
	in := sampleMIMEInput()
	in.From += evil
	in.To = []string{"alice@example.com" + evil}
	in.Cc = []string{"carol@example.com" + evil}
	in.Bcc = []string{"hidden@example.com" + evil}
	in.Subject = "s" + evil
	in.ExtraHeaders = map[string]string{"In-Reply-To": "<m@example.com>" + evil}
	in.Files = []core.OutgoingFile{{Name: "a" + evil, Type: "text/plain" + evil, Content: []byte("x")}}
	raw := mustBuildMIME(t, in)
	for _, line := range strings.Split(string(raw), "\r\n") {
		if strings.HasPrefix(line, "X-Evil") || line == "injected" {
			t.Errorf("injected line %q", line)
		}
	}
	header, _ := mustReadMessage(t, raw)
	if header.Get("X-Evil") != "" {
		t.Errorf("X-Evil header = %q", header.Get("X-Evil"))
	}
}

func TestReadBackMIMERoundTrip(t *testing.T) {
	in := sampleMIMEInput()
	in.Subject = strings.Repeat("Résumé très détaillé ", 8) + "fin"
	in.Files = []core.OutgoingFile{
		{Name: "report 2026.pdf", Type: "application/pdf", Content: bytes.Repeat([]byte("z"), 500)},
		{Name: "données 日本.csv", Type: "text/csv", Content: []byte("a;b")},
		{Name: "empty.bin", Type: "", Content: nil},
	}
	raw := mustBuildMIME(t, in)
	parsed, err := ReadBackMIME(raw)
	if err != nil {
		t.Fatalf("ReadBackMIME: %v", err)
	}
	if !slices.Equal(parsed.To, in.To) || !slices.Equal(parsed.Cc, in.Cc) || !slices.Equal(parsed.Bcc, in.Bcc) {
		t.Errorf("recipients = %q %q %q", parsed.To, parsed.Cc, parsed.Bcc)
	}
	if parsed.Subject != in.Subject {
		t.Errorf("subject = %q, want %q", parsed.Subject, in.Subject)
	}
	want := []core.MailFile{{Name: "report 2026.pdf", Size: 500}, {Name: "données 日本.csv", Size: 3}, {Name: "empty.bin"}}
	if !slices.Equal(parsed.Files, want) {
		t.Errorf("files = %+v, want %+v", parsed.Files, want)
	}
	header, _ := mustReadMessage(t, raw)
	if parsed.MessageID == "" || parsed.MessageID != header.Get("Message-ID") {
		t.Errorf("message id = %q, want %q", parsed.MessageID, header.Get("Message-ID"))
	}
}

func TestBuildMIMEBodiesReadBack(t *testing.T) {
	const htmlBody = "<p>Bonjour à tous, ceci est une très longue ligne qui force le repli quoted-printable = oui.</p><p>Fin</p>"
	const plain = "Bonjour à tous, ceci est une très longue ligne qui force le repli quoted-printable = oui.\nFin"
	for _, tc := range []struct {
		name  string
		files []core.OutgoingFile
	}{
		{"alternative", nil},
		{"mixed", []core.OutgoingFile{{Name: "a.txt", Type: "text/plain", Content: []byte("attached")}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := sampleMIMEInput()
			in.HTMLBody, in.Files = htmlBody, tc.files
			header, body := mustReadMessage(t, mustBuildMIME(t, in))
			extracted := extractMIMEParts(header.Get("Content-Type"), "", "", body, false)
			if got := strings.ReplaceAll(extracted.body, "\r\n", "\n"); got != plain {
				t.Errorf("plain body = %q, want %q", got, plain)
			}
			assertHTMLPartDecodes(t, header.Get("Content-Type"), body, htmlBody)
		})
	}
}

func assertHTMLPartDecodes(t *testing.T, contentType string, body []byte, want string) {
	t.Helper()
	if strings.HasPrefix(contentType, "multipart/mixed") {
		first := mustSplitParts(t, contentType, "multipart/mixed", body)[0]
		contentType, body = first.header.Get("Content-Type"), first.body
	}
	parts := mustSplitParts(t, contentType, "multipart/alternative", body)
	if len(parts) != 2 {
		t.Fatalf("alternative parts = %d, want 2", len(parts))
	}
	got := extractMIMEParts(parts[1].header.Get("Content-Type"), `attachment; filename="h"`,
		parts[1].header.Get("Content-Transfer-Encoding"), parts[1].body, false)
	if decoded := string(got.payloads["part-1"]); decoded != want {
		t.Errorf("html body = %q, want %q", decoded, want)
	}
}

func TestReadBackMIMEAddressHeaders(t *testing.T) {
	raw := "To: \"Alice Example\" <Alice@Example.COM>, bruno@example.com, alice@example.com\r\n" +
		"Cc: =?utf-8?q?=C3=89lodie?= <elodie@example.com>\r\n" +
		"Bcc: not an address\r\n" +
		"Subject:   spaced   \r\n\r\nbody"
	parsed, err := ReadBackMIME([]byte(raw))
	if err != nil {
		t.Fatalf("ReadBackMIME: %v", err)
	}
	if want := []string{"alice@example.com", "bruno@example.com"}; !slices.Equal(parsed.To, want) {
		t.Errorf("To = %q, want %q", parsed.To, want)
	}
	if want := []string{"elodie@example.com"}; !slices.Equal(parsed.Cc, want) {
		t.Errorf("Cc = %q, want %q", parsed.Cc, want)
	}
	if len(parsed.Bcc) != 0 || len(parsed.Files) != 0 || parsed.MessageID != "" {
		t.Errorf("unexpected values: %+v", parsed)
	}
	if parsed.Subject != "spaced" {
		t.Errorf("subject = %q", parsed.Subject)
	}
}

func TestReadBackMIMERejectsUnreadableInput(t *testing.T) {
	for _, tc := range []struct{ name, in string }{
		{"empty", ""},
		{"no header", "not a header\r\n\r\nbody"},
		{"leading continuation", " folded: first\r\n\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadBackMIME([]byte(tc.in))
			if err == nil || !strings.HasPrefix(err.Error(), "read back mime") {
				t.Errorf("ReadBackMIME(%q) error = %v", tc.in, err)
			}
		})
	}
}

func TestReadBackMIMETruncatedInput(t *testing.T) {
	in := sampleMIMEInput()
	in.Files = []core.OutgoingFile{{Name: "é.txt", Type: "text/plain", Content: []byte("content")}}
	raw := mustBuildMIME(t, in)
	for end := 0; end <= len(raw); end++ {
		parsed, err := ReadBackMIME(StripBccHeader(raw[:end]))
		if err == nil && len(parsed.Bcc) != 0 {
			t.Fatalf("Bcc %q survived truncation at %d", parsed.Bcc, end)
		}
	}
}

func TestAddressMails(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []core.SourceRecipient
		want []string
	}{
		{"nil", nil, []string{}},
		{"single", []core.SourceRecipient{{Name: "Alice", Mail: "alice@example.com"}}, []string{"alice@example.com"}},
		{"order and case kept", []core.SourceRecipient{{Mail: "B@Example.com"}, {Mail: "a@example.com"}}, []string{"B@Example.com", "a@example.com"}},
		{"empty value", []core.SourceRecipient{{Name: "Nobody"}}, []string{""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := addressMails(tc.in); !slices.Equal(got, tc.want) {
				t.Errorf("addressMails = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestForwardCitationHTML(t *testing.T) {
	const prefix = "<br><br>---------- Forwarded message ----------<br>From: "
	for _, tc := range []struct {
		name string
		in   core.SourceMessage
		want string
	}{
		{
			"all fields",
			core.SourceMessage{Author: core.SourcePerson{Name: "Alice", Mail: "alice@example.com"},
				ReceivedAt: "2026-01-15T09:30:00Z", Subject: "Hello", Body: "one\ntwo"},
			prefix + "Alice<br>Date: 2026-01-15T09:30:00Z<br>Subject: Hello<br><br>one<br>two",
		},
		{
			"mail when name is absent",
			core.SourceMessage{Author: core.SourcePerson{Mail: "alice@example.com"}},
			prefix + "alice@example.com<br>Date: <br>Subject: <br><br>",
		},
		{"all absent", core.SourceMessage{}, prefix + "<br>Date: <br>Subject: <br><br>"},
		{
			"escaping",
			core.SourceMessage{Author: core.SourcePerson{Name: `A <a@example.com>`},
				ReceivedAt: "<d>", Subject: `R&D "x"`, Body: "<script>'</script>"},
			prefix + "A &lt;a@example.com&gt;<br>Date: &lt;d&gt;<br>Subject: R&amp;D &#34;x&#34;<br><br>&lt;script&gt;&#39;&lt;/script&gt;",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ForwardCitationHTML(tc.in); got != tc.want {
				t.Errorf("ForwardCitationHTML = %q, want %q", got, tc.want)
			}
		})
	}
}

var fileNameRoundTrips = []struct{ name, in, want string }{
	{"ascii", "report.pdf", "report.pdf"},
	{"spaces", "my report 2026.pdf", "my report 2026.pdf"},
	{"quotes", `a"b".txt`, "a_b_.txt"},
	{"line breaks", "a\r\nb.txt", "a  b.txt"},
	{"utf8", "devis-été.pdf", "devis-été.pdf"},
	{"control character", "a\x01b.txt", "a\x01b.txt"},
	{"single backslash", `a\b.txt`, `a\b.txt`},
	{"double backslash", `a\\b.txt`, `a\\b.txt`},
	{"backslash before semicolon", `a\;b.txt`, `a\;b.txt`},
	{"trailing backslash", `trail\`, `trail\`},
	{"trailing double backslash", `trail\\`, `trail\\`},
	{"backslash before quote", `a\"b.txt`, `a\_b.txt`},
	{"utf8 and backslash", `é\a.txt`, `é\a.txt`},
	{"utf8 and trailing backslash", `é\`, `é\`},
	{"long utf8 and backslashes", strings.Repeat(`é\`, 40), strings.Repeat(`é\`, 40)},
}

func TestBuildMIMEFileNameRoundTrip(t *testing.T) {
	for _, tc := range fileNameRoundTrips {
		t.Run(tc.name, func(t *testing.T) {
			in := sampleMIMEInput()
			in.Files = []core.OutgoingFile{{Name: tc.in, Type: "text/plain", Content: []byte("x")}}
			raw := mustBuildMIME(t, in)
			header, body := mustReadMessage(t, raw)
			parts := mustSplitParts(t, header.Get("Content-Type"), "multipart/mixed", body)
			assertFileNameParam(t, parts[1].header.Get("Content-Type"), "name", tc.want)
			assertFileNameParam(t, parts[1].header.Get("Content-Disposition"), "filename", tc.want)
			assertVerifiedFileName(t, raw, in, tc.want)
		})
	}
}

func assertFileNameParam(t *testing.T, value, key, want string) {
	t.Helper()
	_, params, err := mime.ParseMediaType(value)
	if err != nil {
		t.Fatalf("ParseMediaType(%q): %v", value, err)
	}
	if got := wire.DecodeHeader(params[key]); got != want {
		t.Errorf("%s of %q = %q, want %q", key, value, got, want)
	}
}

func assertVerifiedFileName(t *testing.T, raw []byte, in BuildMIMEInput, want string) {
	t.Helper()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	recipients := core.MailRecipients{To: in.To, Cc: in.Cc, Bcc: in.Bcc}
	expected := []core.MailFile{{Name: want, Size: 1}}
	parsed, err := (&Adapter{tr: tr}).verifyMIMEBytes(raw, recipients, expected, in.Subject, true)
	if err != nil {
		t.Fatalf("verifyMIMEBytes: %v", err)
	}
	if !slices.Equal(parsed.Files, expected) {
		t.Errorf("files = %+v, want %+v", parsed.Files, expected)
	}
}
