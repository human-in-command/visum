package gmail

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func mimeTranslator(t *testing.T, lang string) *core.Translator {
	t.Helper()
	tr, err := core.NewTranslator(lang)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func assertNotBuildable(t *testing.T, err error, mention string) {
	t.Helper()
	var connectorErr *core.ConnectorError
	if !errors.As(err, &connectorErr) {
		t.Fatalf("error = %v, want a connector error", err)
	}
	if connectorErr.Code != core.CodeExternal || !strings.Contains(connectorErr.Reason, mention) {
		t.Fatalf("error = %q %q, want %q mentioning %q", connectorErr.Code, connectorErr.Reason, core.CodeExternal, mention)
	}
}

func TestBareSubject(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"  Plan  ", "Plan"},
		{"Re: Plan", "Plan"},
		{"Fwd: Plan", "Plan"},
		{"FW:Plan", "Plan"},
		{"TR : Plan", "Plan"},
		{"Réf: Plan", "Plan"},
		{"RÉP: Plan", "Plan"},
		{" re: FWD:  tr: Plan", "Plan"},
		{"Re:", ""},
		{"AW: Plan", "AW: Plan"},
		{"Plan Re: budget", "Plan Re: budget"},
		{"Report: Plan", "Report: Plan"},
	} {
		if got := bareSubject(tc.in); got != tc.want {
			t.Errorf("bareSubject(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSameThread(t *testing.T) {
	for _, tc := range []struct {
		reply, original string
		want            bool
	}{
		{"Re: Plan", "Plan", true},
		{"RE: re: PLAN ", "plan", true},
		{"Fwd: Plan", "TR: Plan", true},
		{"", "Re:", true},
		{"Re: Plan B", "Plan", false},
		{"AW: Plan", "Plan", false},
	} {
		if got := sameThread(tc.reply, tc.original); got != tc.want {
			t.Errorf("sameThread(%q, %q) = %v, want %v", tc.reply, tc.original, got, tc.want)
		}
	}
}

func TestForwardCitation(t *testing.T) {
	full := gmailMessage{Payload: &gmailPart{Headers: []gmailHeader{
		{Name: "Cc", Value: "camille@example.test"},
		{Name: "To", Value: "robin@example.test"},
		{Name: "Subject", Value: "=?utf-8?q?Devis_=C3=A9t=C3=A9?="},
		{Name: "Date", Value: "Mon, 2 Mar 2026 10:00:00 +0000"},
		{Name: "From", Value: "Alex <alex@example.test>"},
	}}}
	sparse := gmailMessage{Payload: &gmailPart{Headers: []gmailHeader{
		{Name: "From", Value: ""},
		{Name: "Subject", Value: "A & B"},
	}}}
	for _, tc := range []struct {
		name, lang, body, want string
		msg                    gmailMessage
	}{
		{
			name: "english full", lang: "en", msg: full, body: "first\n<b>second</b>",
			want: "<br><div>---------- Forwarded message ----------<br>From: Alex &lt;alex@example.test&gt;" +
				"<br>Date: Mon, 2 Mar 2026 10:00:00 +0000<br>Subject: Devis été<br>To: robin@example.test" +
				"<br>Cc: camille@example.test<br><br>first<br>&lt;b&gt;second&lt;/b&gt;</div>",
		},
		{
			name: "french sparse", lang: "fr", msg: sparse, body: "corps",
			want: "<br><div>---------- Message transféré ----------<br>Objet : A &amp; B<br><br>corps</div>",
		},
		{
			name: "no payload", lang: "en", msg: gmailMessage{}, body: "",
			want: "<br><div>---------- Forwarded message ----------<br><br></div>",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := forwardCitation(tc.msg, tc.body, mimeTranslator(t, tc.lang)); got != tc.want {
				t.Fatalf("forwardCitation = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateMIMEHeaders(t *testing.T) {
	tr := mimeTranslator(t, "en")
	extra := func(name, value string) outgoingMIMEInput {
		return outgoingMIMEInput{ExtraHeaders: map[string]string{name: value}}
	}
	const injected = "x\r\nBcc: eve@example.test"
	for _, tc := range []struct {
		name    string
		in      outgoingMIMEInput
		refused string
	}{
		{name: "no recipient is left to the caller", in: outgoingMIMEInput{}},
		{name: "valid", in: outgoingMIMEInput{To: []string{"alex@example.test"}, Subject: "Plan"}},
		{name: "to", in: outgoingMIMEInput{To: []string{"alex@example.test", injected}}, refused: "header To:"},
		{name: "cc", in: outgoingMIMEInput{Cc: []string{"a\rb"}}, refused: "header Cc:"},
		{name: "bcc", in: outgoingMIMEInput{Bcc: []string{"a\nb"}}, refused: "header Bcc:"},
		{name: "subject", in: outgoingMIMEInput{Subject: injected}, refused: "header Subject:"},
		{name: "in reply to", in: extra("In-Reply-To", injected), refused: "header In-Reply-To:"},
		{name: "references", in: extra("References", "<a>\n<b>"), refused: "header References:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateMIMEHeaders(tc.in, tr)
			if tc.refused != "" {
				assertNotBuildable(t, err, tc.refused)
				return
			}
			if err != nil {
				t.Fatalf("validateMIMEHeaders error = %v", err)
			}
		})
	}
}

func fileNames(files []core.OutgoingFile) []string {
	out := []string{}
	for _, f := range files {
		out = append(out, f.Name)
	}
	return out
}

func TestSplitOutgoingFiles(t *testing.T) {
	tr := mimeTranslator(t, "en")
	images, attachments, err := splitOutgoingFiles([]core.OutgoingFile{
		{Name: "a.pdf", Type: "application/pdf"},
		{Name: "b.png", Type: " Image/PNG ", ContentID: "b"},
		{Name: "c.png", Type: "image/png"},
		{Name: "", Type: "image/gif", ContentID: "d"},
	}, tr)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fileNames(images), []string{"b.png", ""}) ||
		!slices.Equal(fileNames(attachments), []string{"a.pdf", "c.png"}) {
		t.Fatalf("images = %q, attachments = %q", fileNames(images), fileNames(attachments))
	}
	for _, mediaType := range []string{"", "image", "image/", "text/plain", "image/png; a=b", "image/p ng"} {
		_, _, err := splitOutgoingFiles([]core.OutgoingFile{{Name: "bad.bin", Type: mediaType, ContentID: "x"}}, tr)
		assertNotBuildable(t, err, "inline image bad.bin")
	}
}

func TestEncodeMIMEFilenameAndNoLineBreaks(t *testing.T) {
	for in, want := range map[rune]rune{'\r': ' ', '\n': ' ', '\t': '\t', 'a': 'a', 'é': 'é'} {
		if got := noLineBreaks(in); got != want {
			t.Errorf("noLineBreaks(%q) = %q, want %q", in, got, want)
		}
	}
	for _, tc := range []struct{ in, decoded string }{
		{"report.pdf", "report.pdf"},
		{`a"b".txt`, "a_b_.txt"},
		{"a\r\nb.txt", "a  b.txt"},
		{"devis-été.pdf", "devis-été.pdf"},
		{"a\x01b.txt", "a\x01b.txt"},
	} {
		got := encodeMIMEFilename(tc.in)
		if strings.ContainsAny(got, "\r\n\"\x01é") {
			t.Errorf("encodeMIMEFilename(%q) = %q holds a raw unsafe character", tc.in, got)
		}
		if decoded := wire.DecodeHeader(got); decoded != tc.decoded {
			t.Errorf("encodeMIMEFilename(%q) decodes to %q, want %q", tc.in, decoded, tc.decoded)
		}
	}
}

func mimeShape(t *testing.T, contentType string, body io.Reader) string {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatalf("content type %q: %v", contentType, err)
	}
	if !strings.HasPrefix(mediaType, "multipart/") {
		return mediaType
	}
	reader := multipart.NewReader(body, params["boundary"])
	var children []string
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return mediaType + "(" + strings.Join(children, " ") + ")"
		}
		if err != nil {
			t.Fatalf("next part of %s: %v", mediaType, err)
		}
		children = append(children, mimeShape(t, part.Header.Get("Content-Type"), part))
	}
}

func builtMessage(t *testing.T, in outgoingMIMEInput) (*mail.Message, []byte) {
	t.Helper()
	raw, err := buildOutgoingMIME(in, mimeTranslator(t, "en"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(raw, []byte("\n")) != bytes.Count(raw, []byte("\r\n")) {
		t.Fatalf("bare line feed in %q", raw)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return msg, raw
}

func TestBuildOutgoingMIMEStructure(t *testing.T) {
	image := core.OutgoingFile{Name: "logo.png", Type: "image/png", ContentID: "logo", Content: []byte("png")}
	file := core.OutgoingFile{Name: "a.pdf", Type: "application/pdf", Content: []byte("pdf")}
	const plain = "multipart/alternative(text/plain text/html)"
	const related = "multipart/alternative(text/plain multipart/related(text/html image/png))"
	for _, tc := range []struct {
		name, html, want string
		files            []core.OutgoingFile
	}{
		{name: "empty body", want: plain},
		{name: "text only", html: "hello", want: plain},
		{name: "html", html: "<p>hello</p>", want: plain},
		{name: "inline image", html: `<img src="cid:logo">`, files: []core.OutgoingFile{image}, want: related},
		{name: "attachment", html: "hello", files: []core.OutgoingFile{file}, want: "multipart/mixed(" + plain + " application/pdf)"},
		{name: "all", html: "<p>hello</p>", files: []core.OutgoingFile{file, image}, want: "multipart/mixed(" + related + " application/pdf)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg, _ := builtMessage(t, outgoingMIMEInput{To: []string{"alex@example.test"}, HTMLBody: tc.html, Files: tc.files})
			if got := mimeShape(t, msg.Header.Get("Content-Type"), msg.Body); got != tc.want {
				t.Fatalf("shape = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestBuildOutgoingMIMEHeaders(t *testing.T) {
	msg, _ := builtMessage(t, outgoingMIMEInput{
		To:      []string{"alex@example.test", "robin@example.test"},
		Cc:      []string{"camille@example.test"},
		Subject: "Été",
		ExtraHeaders: map[string]string{
			"in-reply-to": "<a@example.test>",
			"references":  "<b@example.test> <a@example.test>",
			"x-empty":     "",
		},
	})
	for name, want := range map[string]string{
		"To":           "alex@example.test, robin@example.test",
		"Cc":           "camille@example.test",
		"Subject":      "=?utf-8?q?=C3=89t=C3=A9?=",
		"In-Reply-To":  "<a@example.test>",
		"References":   "<b@example.test> <a@example.test>",
		"Mime-Version": "1.0",
	} {
		if got := msg.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"Bcc", "X-Empty"} {
		if _, found := msg.Header[name]; found {
			t.Errorf("unexpected header %s", name)
		}
	}
}

func TestBuildOutgoingMIMEAttachmentTypes(t *testing.T) {
	for in, want := range map[string]string{
		"":                 "application/octet-stream",
		"pdf":              "application/octet-stream",
		"image/":           "application/octet-stream",
		"text/html":        "application/octet-stream",
		"message/rfc822":   "application/octet-stream",
		"multipart/mixed":  "application/octet-stream",
		"image/png; a=b":   "application/octet-stream",
		" Application/PDF": "application/pdf",
	} {
		_, raw := builtMessage(t, outgoingMIMEInput{Files: []core.OutgoingFile{{Name: "f.bin", Type: in}}})
		header := "Content-Type: " + want + `; name="f.bin"`
		if !bytes.Contains(raw, []byte(header)) {
			t.Errorf("type %q: missing %q", in, header)
		}
	}
}

func TestBuildOutgoingMIMEInlineImageHeaders(t *testing.T) {
	_, raw := builtMessage(t, outgoingMIMEInput{Files: []core.OutgoingFile{
		{Type: "image/png", ContentID: "<a\r\nX-Injected: 1>"},
	}})
	for _, want := range []string{"<a  X-Injected: 1>", "Content-Disposition: inline\r\n", "Content-Type: image/png\r\n"} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Errorf("missing %q in %q", want, raw)
		}
	}
	if bytes.Contains(raw, []byte("\r\nX-Injected")) {
		t.Errorf("content id injected a header: %q", raw)
	}
}

func TestBuildOutgoingMIMERefusals(t *testing.T) {
	tr := mimeTranslator(t, "en")
	for _, tc := range []struct {
		in      outgoingMIMEInput
		mention string
	}{
		{outgoingMIMEInput{Subject: "a\nb"}, "header Subject:"},
		{outgoingMIMEInput{Files: []core.OutgoingFile{{Name: "a.txt", Type: "text/plain", ContentID: "a"}}}, "inline image a.txt"},
	} {
		raw, err := buildOutgoingMIME(tc.in, tr)
		if raw != nil {
			t.Errorf("refused message still built: %q", raw)
		}
		assertNotBuildable(t, err, tc.mention)
	}
}

func TestParseDraftMIMERoundTripInlineAndAttachment(t *testing.T) {
	_, raw := builtMessage(t, outgoingMIMEInput{
		To:       []string{"Alex <Alex@Example.test>"},
		Subject:  "Plan",
		HTMLBody: `<p>Voilà</p><img src="cid:logo">`,
		Files: []core.OutgoingFile{
			{Name: "a.pdf", Type: "application/pdf", Content: bytes.Repeat([]byte("x"), 200)},
			{Name: "été.png", Type: "image/png", ContentID: "<logo>", Content: []byte("png")},
		},
	})
	got, err := parseDraftMIME(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subject != "Plan" || !slices.Equal(got.To, []string{"alex@example.test"}) || len(got.Cc)+len(got.Bcc) != 0 {
		t.Fatalf("headers = %+v", got)
	}
	if !slices.Equal(got.Files, []core.MailFile{{Name: "a.pdf", Size: 200}}) {
		t.Fatalf("files = %+v", got.Files)
	}
	if !slices.Equal(got.Images, []core.MailFile{{Name: "été.png", Size: 3, ContentID: "logo"}}) {
		t.Fatalf("images = %+v", got.Images)
	}
}

func TestParseDraftAddresses(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in, want []string
	}{
		{"none", nil, []string{}},
		{"blank", []string{"", "  "}, []string{}},
		{"only commas", []string{" , ,"}, []string{}},
		{
			"display names", []string{`"Doe, Alex" <Alex@Example.test>, Robin <robin@example.test>`},
			[]string{"alex@example.test", "robin@example.test"},
		},
		{"encoded name", []string{"=?utf-8?q?Ren=C3=A9?= <rene@example.test>"}, []string{"rene@example.test"}},
		{
			"several values", []string{"alex@example.test", "robin@example.test"},
			[]string{"alex@example.test", "robin@example.test"},
		},
		{
			"invalid entry kept lowercased", []string{"Alex <ALEX@example.test>, Not-An-Address, "},
			[]string{"alex@example.test", "not-an-address"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parseDraftAddresses(tc.in)
			if got == nil || !slices.Equal(got, tc.want) {
				t.Fatalf("parseDraftAddresses(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}

func TestWalkDraftPartsLeaf(t *testing.T) {
	const attached = `attachment; filename="a.txt"`
	for _, tc := range []struct {
		name, ct, cd, cte, cid, body string
		files, images                []core.MailFile
	}{
		{name: "utf8 text", ct: "text/plain", cd: attached, body: "été", files: []core.MailFile{{Name: "a.txt", Size: 5}}},
		{name: "base64", cd: attached, cte: "BASE64", body: "aGVs\r\nbG8=", files: []core.MailFile{{Name: "a.txt", Size: 5}}},
		{name: "quoted printable", cd: attached, cte: "quoted-printable", body: "=C3=A9t=\r\n=C3=A9", files: []core.MailFile{{Name: "a.txt", Size: 5}}},
		{name: "broken base64 kept raw", cd: attached, cte: "base64", body: "%%%", files: []core.MailFile{{Name: "a.txt", Size: 3}}},
		{name: "name from content type", ct: `application/pdf; name="b.pdf"`, files: []core.MailFile{{Name: "b.pdf"}}},
		{name: "broken content type", ct: ";;;", cd: attached, files: []core.MailFile{{Name: "a.txt"}}},
		{name: "broken parameter", ct: "text/plain; bad=", cd: attached, files: []core.MailFile{{Name: "a.txt"}}},
		{name: "multipart without boundary", ct: "multipart/mixed", body: "junk"},
		{name: "unnamed body", ct: "text/html", body: "<p></p>"},
		{name: "inline image", ct: "image/png", cd: "Inline", cid: " <c> ", body: "png", images: []core.MailFile{{ContentID: "c", Size: 3}}},
		{name: "content id without inline", cd: attached, cid: "<c>", files: []core.MailFile{{Name: "a.txt"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out parsedDraftMIME
			walkDraftParts(tc.ct, tc.cd, tc.cte, tc.cid, []byte(tc.body), &out, 0)
			if !slices.Equal(out.Files, tc.files) || !slices.Equal(out.Images, tc.images) {
				t.Fatalf("files = %+v, images = %+v", out.Files, out.Images)
			}
		})
	}
}

const oneAttachmentBody = "--b\r\nContent-Disposition: attachment; filename=\"a.txt\"\r\n\r\nok\r\n--b--\r\n"

func TestWalkDraftPartsDepthAndTruncation(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		depth      int
		want       int
	}{
		{name: "last allowed level", body: oneAttachmentBody, depth: maxPartDepth - 1, want: 1},
		{name: "cap reached", body: oneAttachmentBody, depth: maxPartDepth},
		{name: "cap passed", body: oneAttachmentBody, depth: maxPartDepth + 5},
		{name: "truncated part", body: oneAttachmentBody[:len(oneAttachmentBody)-len("\r\n--b--\r\n")]},
		{name: "no boundary line", body: "junk"},
		{name: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out parsedDraftMIME
			walkDraftParts("multipart/mixed; boundary=b", "", "", "", []byte(tc.body), &out, tc.depth)
			if len(out.Files) != tc.want || len(out.Images) != 0 {
				t.Fatalf("files = %+v, images = %+v, want %d files", out.Files, out.Images, tc.want)
			}
		})
	}
}

func TestReadPartAndClose(t *testing.T) {
	for _, tc := range []struct {
		body, want string
		wantErr    error
	}{
		{body: oneAttachmentBody, want: "ok"},
		{body: "--b\r\n\r\ncut", want: "cut", wantErr: io.ErrUnexpectedEOF},
	} {
		part, err := multipart.NewReader(strings.NewReader(tc.body), "b").NextPart()
		if err != nil {
			t.Fatal(err)
		}
		got, err := readPartAndClose(part)
		if !errors.Is(err, tc.wantErr) || string(got) != tc.want {
			t.Errorf("readPartAndClose = %q, %v, want %q, %v", got, err, tc.want, tc.wantErr)
		}
	}
}

func TestParseDraftMIMEMalformed(t *testing.T) {
	for _, raw := range []string{"", "no header separator", "Subject: x\r\nbroken line\r\n\r\n"} {
		if _, err := parseDraftMIME([]byte(raw)); err == nil {
			t.Errorf("parseDraftMIME(%q) accepted", raw)
		}
	}
	got, err := parseDraftMIME([]byte("Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Disposition: attach"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Files == nil || got.Images == nil || len(got.Files)+len(got.Images) != 0 {
		t.Fatalf("truncated draft = %+v", got)
	}
}

func TestOutgoingMIMEFileNameRoundTrip(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, raw := builtMessage(t, outgoingMIMEInput{
				HTMLBody: `<img src="cid:logo">`,
				Files: []core.OutgoingFile{
					{Name: tc.in, Type: "text/plain", Content: []byte("x")},
					{Name: tc.in, Type: "image/png", ContentID: "logo", Content: []byte("png")},
				},
			})
			assertDraftFileNames(t, raw, tc.want)
		})
	}
}

func assertDraftFileNames(t *testing.T, raw []byte, want string) {
	t.Helper()
	got, err := parseDraftMIME(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Files, []core.MailFile{{Name: want, Size: 1}}) {
		t.Errorf("files = %+v, want name %q", got.Files, want)
	}
	if !slices.Equal(got.Images, []core.MailFile{{Name: want, Size: 3, ContentID: "logo"}}) {
		t.Errorf("images = %+v, want name %q", got.Images, want)
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		key, value, ok := strings.Cut(line, ": ")
		if !ok || !strings.Contains(value, "name=") {
			continue
		}
		if _, _, err := mime.ParseMediaType(value); err != nil {
			t.Errorf("%s: %q: %v", key, value, err)
		}
	}
}
