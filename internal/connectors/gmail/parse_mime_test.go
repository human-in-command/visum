package gmail

import (
	"encoding/base64"
	"testing"
)

func textPart(id, mediaType, content string) gmailPart {
	return gmailPart{PartID: id, MimeType: mediaType, Body: &gmailBody{Data: base64.RawURLEncoding.EncodeToString([]byte(content))}}
}

func container(mediaType string, parts ...gmailPart) gmailPart {
	return gmailPart{MimeType: mediaType, Parts: parts}
}

func TestBodyFollowsMultipartSemantics(t *testing.T) {
	plain := textPart("1", "text/plain", "Plain version")
	html := textPart("2", "text/html", "<p>HTML version</p>")
	footer := textPart("3", "text/plain", "Legal footer")
	image := gmailPart{PartID: "4", MimeType: "image/png", Headers: []gmailHeader{{Name: "Content-ID", Value: "<img1>"}}, Body: &gmailBody{Size: 3}}
	withImage := container("multipart/related", textPart("2", "text/html", `<p>Chart <img src="cid:img1"></p>`), image)
	for name, tc := range map[string]struct {
		payload gmailPart
		want    string
		images  int
	}{
		"mixed keeps html and footer":    {container("multipart/mixed", html, footer), "HTML version\n\nLegal footer", 0},
		"mixed keeps related and footer": {container("multipart/mixed", withImage, footer), "Chart [image 1]\n\nLegal footer", 1},
		"alternative keeps plain":        {container("multipart/alternative", plain, html), "Plain version", 0},
		"alternative falls back to html": {container("multipart/alternative", textPart("1", "text/plain", " "), withImage), "Chart [image 1]", 1},
		"nested alternative and footer": {
			container("multipart/mixed", container("multipart/alternative", plain, html), footer), "Plain version\n\nLegal footer", 0,
		},
	} {
		t.Run(name, func(t *testing.T) {
			text, files, images, err := bodyAndFiles(&tc.payload, nil)
			if err != nil || text != tc.want || len(files) != 0 || len(images) != tc.images {
				t.Errorf("got text=%q files=%+v images=%+v err=%v", text, files, images, err)
			}
		})
	}
}

func TestUnnamedPartsAreListedAsFiles(t *testing.T) {
	payload := container("multipart/mixed",
		container("multipart/related",
			textPart("0.0", "text/html", `<img src="cid:img1">`),
			gmailPart{PartID: "0.1", MimeType: "image/png", Headers: []gmailHeader{{Name: "Content-ID", Value: "<img1>"}}, Body: &gmailBody{Size: 3}},
		),
		gmailPart{PartID: "1", MimeType: "application/pdf", Body: &gmailBody{Size: 9, AttachmentID: "att-1"}},
		gmailPart{PartID: "2", MimeType: "text/plain", Headers: []gmailHeader{{Name: "Content-Disposition", Value: "attachment"}}},
	)
	text, files, images, err := bodyAndFiles(&payload, nil)
	if err != nil || text != "[image 1]" {
		t.Fatalf("text=%q err=%v", text, err)
	}
	if len(files) != 2 || files[0].Name != "piece-1" || files[0].ID != "1" || files[1].Name != "piece-2" {
		t.Errorf("files = %+v", files)
	}
	if len(images) != 1 || images[0].Name != "image-1" {
		t.Errorf("images = %+v", images)
	}
}
