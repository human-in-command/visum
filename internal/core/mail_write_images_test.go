package core

import (
	"slices"
	"strings"
	"testing"
)

func TestImagePlaceholders(t *testing.T) {
	text := "[image: a] [Image:\tb c ] [image: a] [image:] [image: x\ny] [\u0131mage: d] [image: ]]"
	if got := ImagePlaceholders(text); !slices.Equal(got, []string{"a", "b c", "d", " "}) {
		t.Errorf("placeholders %q", got)
	}
}

func TestParseInlineOptions(t *testing.T) {
	tr := mustTranslator(t, "en")
	options, refusals := ParseInlineOptions([]string{"a=1.png", " b = x=y.png", "a=2", "c", "=x", "d=", "e]=x", "f\ng=x"}, tr)
	if !slices.Equal(options, []InlineOption{{"a", "1.png"}, {"b", "x=y.png"}}) {
		t.Errorf("options %+v", options)
	}
	checkRefusals(t, "options", refusals, slices.Repeat([]string{CodeInlineImageRefused}, 6)...)
	if refusals[0].Reason != `--inline: the name "a" is given twice` {
		t.Errorf("reason %q", refusals[0].Reason)
	}
}

func TestPlaceholderRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name, text string
		names      []string
		want       int
	}{
		{"neither", "Good evening", nil, 0},
		{"both", "[image: a]", []string{"a"}, 0},
		{"placeholder alone", "[image: a]", nil, 1},
		{"image alone", "Good evening", []string{"a"}, 1},
		{"another name", "[image: a]", []string{"A"}, 2},
	} {
		checkRefusals(t, c.name, PlaceholderRefusals(c.text, c.names, tr), slices.Repeat([]string{CodeInlineImageRefused}, c.want)...)
	}
}

func TestImageRefusals(t *testing.T) {
	const png = "\x89PNG\r\n\x1a\n"
	pad := func(magic string, size int64) []byte {
		return append([]byte(magic), make([]byte, size-int64(len(magic)))...)
	}
	for _, c := range []struct {
		name    string
		content []byte
		media   string
		want    int
	}{
		{"png", []byte(png), "image/png", 0},
		{"jpeg", []byte("\xff\xd8\xff\xe0"), "image/jpeg", 0},
		{"gif 87", []byte("GIF87a"), "image/gif", 0},
		{"gif 89", []byte("GIF89a"), "image/gif", 0},
		{"as big as allowed", pad(png, InlineImageMax), "image/png", 0},
		{"one byte too many", pad(png, InlineImageMax+1), "image/png", 1},
		{"empty", nil, "", 1},
		{"first bytes cut", []byte(png[:7]), "", 1},
		{"svg", []byte("<svg>"), "", 1},
		{"other gif", []byte("GIF88a"), "", 1},
	} {
		if got := ImageType(c.content); got != c.media {
			t.Errorf("%s: type %q, want %q", c.name, got, c.media)
		}
		checkRefusals(t, c.name, ImageRefusals("a", c.content, mustTranslator(t, "en")), slices.Repeat([]string{CodeInlineImageRefused}, c.want)...)
	}
}

// TestImageContentID holds the content ids `mail.cid_image` gives.
func TestImageContentID(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, c := range []struct{ name, seal, want string }{
		{"logo", b, "img-f56da9f78e59ad9a@inline"},
		{"a\u00e9", a, "img-afb45d2d96031512@inline"},
		{"logo", "", ""},
		{"logo", "abc", ""},
		{"\xff", a, ""},
	} {
		if got := ImageContentID(c.name, c.seal); got != c.want {
			t.Errorf("ImageContentID(%q, %q) = %q, want %q", c.name, c.seal, got, c.want)
		}
	}
}

func TestEmbedImages(t *testing.T) {
	images := []BodyImage{{"a & b", MailImageSource("x'1")}, {"logo", MailImageSource("2")}}
	const html = "<p>[image: a &amp; b] [IMAGE:logo ] [image: other]</p>"
	const want = `<p><img src="cid:x&#x27;1" alt="a &amp; b"> <img src="cid:2" alt="logo"> [image: other]</p>`
	if got := EmbedImages(html, images); got != want {
		t.Errorf("body %q, want %q", got, want)
	}
	if got := EmbedImages("[image: logo]", HostedImages([]string{"x", "logo"})); got != `<img src="../hostedContents/2/$value" alt="logo">` {
		t.Errorf("hosted image %q", got)
	}
	if got := EmbedImages("[image: logo]", nil); got != "[image: logo]" {
		t.Errorf("body without an image %q", got)
	}
}

func TestSealedImageRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	logo := MailFile{Name: "logo", Size: 5, Seal: strings.Repeat("a", 64), ContentID: "img-1@inline"}
	changed, attachment := logo, logo
	changed.Seal, attachment.ContentID = strings.Repeat("b", 64), ""
	checkRefusals(t, "none", SealedImageRefusals(nil, nil, tr))
	checkRefusals(t, "the same", SealedImageRefusals([]MailFile{logo}, []MailFile{logo, attachment}, tr))
	checkRefusals(t, "changed", SealedImageRefusals([]MailFile{logo}, []MailFile{changed}, tr), CodePreflightAttachmentsDifferent)
	checkRefusals(t, "added", SealedImageRefusals(nil, []MailFile{logo}, tr), CodePreflightAttachmentsDifferent)
	checkRefusals(t, "removed", SealedImageRefusals([]MailFile{logo}, nil, tr), CodePreflightAttachmentsDifferent)
}

func TestCompareDraftImages(t *testing.T) {
	tr := mustTranslator(t, "en")
	logo := MailFile{Name: "logo", Size: 1000, ContentID: "img-1@inline"}
	for _, c := range []struct {
		name  string
		image MailFile
		draft []MailFile
		want  []string
	}{
		{"there, beside a signature", logo, []MailFile{{ContentID: "sig"}, {ContentID: "<img-1@inline>", Size: 1200}}, nil},
		{"missing", logo, []MailFile{{ContentID: "sig"}}, []string{"image in the body missing from the draft: logo"}},
		{"another size", logo, []MailFile{{ContentID: "img-1@inline", Size: 9000}}, []string{"different size for logo (announced 1000, draft 9000)"}},
		{"no content id on either side", MailFile{Name: "logo"}, []MailFile{{}}, []string{"image in the body missing from the draft: logo"}},
	} {
		if got := CompareDraftImages([]MailFile{c.image}, c.draft, tr); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPostedImagesGap(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name string
		sent int
		seen *int
		told bool
	}{
		{"no image", 0, nil, false}, {"all there", 2, ptr(2), false}, {"more than sent", 1, ptr(2), false},
		{"one missing", 2, ptr(1), true}, {"not read again", 1, nil, true},
	} {
		got := PostedImagesGap(c.sent, c.seen, tr)
		if (got != "") != c.told {
			t.Errorf("%s: %q", c.name, got)
		}
		if c.told {
			checkSentence(t, c.name, got)
		}
	}
}
