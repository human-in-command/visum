package imap

import (
	"strings"
	"testing"
)

func mimeEntity(contentType, body string) string {
	return "Content-Type: " + contentType + "\r\n\r\n" + body
}

func mimeContainer(subtype string, parts ...string) string {
	boundary := "b-" + subtype
	return mimeEntity("multipart/"+subtype+"; boundary="+boundary,
		"--"+boundary+"\r\n"+strings.Join(parts, "\r\n--"+boundary+"\r\n")+"\r\n--"+boundary+"--")
}

func TestBodyFollowsMultipartSemantics(t *testing.T) {
	plain := mimeEntity("text/plain", "Plain version")
	html := mimeEntity("text/html", "<p>HTML version</p>")
	footer := mimeEntity("text/plain", "Legal footer")
	image := "Content-ID: <img1>\r\n" + mimeEntity("image/png", "png")
	withImage := mimeContainer("related", mimeEntity("text/html", `<p>Chart <img alt="sales" src="cid:img1"></p>`), image)
	for name, tc := range map[string]struct{ raw, want string }{
		"mixed keeps html and footer":    {mimeContainer("mixed", html, footer), "HTML version\n\nLegal footer"},
		"mixed keeps related and footer": {mimeContainer("mixed", withImage, footer), "Chart  sales\n\nLegal footer"},
		"alternative keeps plain":        {mimeContainer("alternative", plain, html), "Plain version"},
		"alternative falls back to html": {mimeContainer("alternative", mimeEntity("text/plain", " "), withImage), "Chart  sales"},
		"nested alternative and footer": {
			mimeContainer("mixed", mimeContainer("alternative", plain, html), footer), "Plain version\n\nLegal footer",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := parseNestedMailBody(t, tc.raw+"\r\n"); got != tc.want {
				t.Errorf("body = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUnnamedBinaryPartsAreListedAsFiles(t *testing.T) {
	raw := mimeContainer("mixed",
		mimeContainer("related",
			mimeEntity("text/html", `<img src="cid:img1">`),
			"Content-ID: <img1>\r\n"+mimeEntity("image/png", "inline"),
		),
		mimeEntity("application/pdf", "unnamed pdf"),
		mimeEntity("application/zip; name=kept.zip", "zipped"),
	)
	files, payloads, err := ExtractAttachments([]byte(raw + "\r\n"))
	if err != nil || len(files) != 2 {
		t.Fatalf("files=%+v err=%v", files, err)
	}
	if files[0].ID != "part-1" || files[0].Name != "kept.zip" {
		t.Errorf("named file = %+v", files[0])
	}
	if files[1].Name != "piece-2" || files[1].Type != "application/pdf" || string(payloads[files[1].ID]) != "unnamed pdf" {
		t.Errorf("unnamed file = %+v payload=%q", files[1], payloads[files[1].ID])
	}
}
