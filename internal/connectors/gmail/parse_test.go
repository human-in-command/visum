package gmail

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestSourceClassAndHasAnyLabel(t *testing.T) {
	for _, tc := range []struct {
		labels []string
		want   string
	}{
		{nil, core.SourceClassPrimary},
		{[]string{"INBOX", "IMPORTANT"}, core.SourceClassPrimary},
		{[]string{"CATEGORY_PROMOTIONS"}, core.SourceClassOther},
		{[]string{"INBOX", "CATEGORY_SOCIAL"}, core.SourceClassOther},
		{[]string{"CATEGORY_UPDATES"}, core.SourceClassOther},
		{[]string{"CATEGORY_FORUMS"}, core.SourceClassOther},
	} {
		if got := sourceClass(tc.labels); got != tc.want {
			t.Errorf("sourceClass(%v) = %q, want %q", tc.labels, got, tc.want)
		}
	}

	if !hasAnyLabel([]string{"INBOX", "SENT"}, "SPAM", "SENT") {
		t.Error("expected hasAnyLabel to match SENT")
	}
	if hasAnyLabel([]string{"INBOX"}, "SPAM", "TRASH") {
		t.Error("expected hasAnyLabel to return false")
	}
}

func TestDecodeBase64URL(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"whitespace only", " \t\r\n ", ""},
		{"unpadded", base64.RawURLEncoding.EncodeToString([]byte("hello world?")), "hello world?"},
		{"padded", base64.URLEncoding.EncodeToString([]byte("hello world?")), "hello world?"},
		{"wrapped", "aGVs\r\nbG8g\t d29y\nbGQ=", "hello world"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeBase64URL(tc.in)
			if err != nil {
				t.Fatalf("decodeBase64URL(%q) error = %v", tc.in, err)
			}
			if string(got) != tc.want {
				t.Fatalf("decodeBase64URL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseAddressesAndSplitAddressChunks(t *testing.T) {
	if got := parseAddresses("   "); got != nil {
		t.Fatalf("blank parseAddresses = %+v, want nil", got)
	}

	chunks := splitAddressChunks(`"Doe, \"Jane\"" <jane@example.com>, Bob <bob@example.com>, <a,<b@c.com>>`)
	if len(chunks) != 3 {
		t.Fatalf("len(splitAddressChunks) = %d (%v), want 3", len(chunks), chunks)
	}

	addrs := parseAddresses(`"Doe, \"Jane\"" <JANE@example.com>, =?UTF-8?Q?Ren=C3=A9?= <rene@example.com>`)
	if len(addrs) != 2 {
		t.Fatalf("len(parseAddresses) = %d (%+v), want 2", len(addrs), addrs)
	}
	if addrs[0].Name != `Doe, "Jane"` || addrs[0].Mail != "jane@example.com" {
		t.Errorf("addrs[0] = %+v", addrs[0])
	}
	if addrs[1].Name != "René" || addrs[1].Mail != "rene@example.com" {
		t.Errorf("addrs[1] = %+v", addrs[1])
	}

	fallback := parseAddresses(`not-an-address, Alice <alice@example.com>`)
	if len(fallback) != 1 || fallback[0].Mail != "alice@example.com" {
		t.Fatalf("fallback = %+v, want only alice@example.com", fallback)
	}
}

func TestCollectRecipients(t *testing.T) {
	got := collectRecipients(map[string]string{
		"to": `Alice <alice@example.com>, ALICE@example.com, Bob <bob@example.com>`,
		"cc": `Alice <alice@example.com>, carol@example.com, Carol <CAROL@example.com>`,
	})
	if len(got) != 4 {
		t.Fatalf("len(collectRecipients) = %d (%+v), want 4", len(got), got)
	}
	want := []core.SourceRecipient{
		{Name: "Alice", Mail: "alice@example.com", Role: "to"},
		{Name: "Bob", Mail: "bob@example.com", Role: "to"},
		{Name: "Alice", Mail: "alice@example.com", Role: "cc"},
		{Name: "", Mail: "carol@example.com", Role: "cc"},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestLeafPartsRespectsDepthCap(t *testing.T) {
	if got := leafParts(nil); got != nil {
		t.Fatalf("leafParts(nil) = %+v, want nil", got)
	}

	root := &gmailPart{PartID: "0", MimeType: "multipart/mixed"}
	cur := root
	for i := 0; i <= maxPartDepth+2; i++ {
		child := gmailPart{PartID: "d", MimeType: "multipart/mixed"}
		cur.Parts = []gmailPart{child}
		cur = &cur.Parts[0]
	}
	leaves := leafParts(root)
	if len(leaves) != 1 || len(leaves[0].Parts) == 0 {
		t.Fatalf("expected depth cap to stop before deepest node, got %d leaves (child count=%d)", len(leaves), len(leaves[0].Parts))
	}
}

func TestBodyAndFiles(t *testing.T) {
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

	payload := &gmailPart{
		MimeType: "multipart/mixed",
		Parts: []gmailPart{
			{MimeType: "multipart/alternative", Parts: []gmailPart{
				{PartID: "1", MimeType: "text/plain", Body: &gmailBody{Data: b64("Plain body")}},
				{PartID: "2", MimeType: "text/html", Body: &gmailBody{Data: b64("<p>HTML body</p>")}},
			}},
			{PartID: "3", MimeType: "text/plain", Filename: "notes.txt", Body: &gmailBody{Size: 12, Data: b64("attachment")}},
			{PartID: "4", MimeType: "image/png", Filename: "logo.png", Headers: []gmailHeader{{Name: "Content-ID", Value: "<logo@cid>"}}, Body: &gmailBody{Size: 99}},
		},
	}

	text, files, images, err := bodyAndFiles(payload, nil)
	if err != nil {
		t.Fatalf("bodyAndFiles error = %v", err)
	}
	if text != "Plain body" {
		t.Errorf("text = %q, want Plain body", text)
	}
	if len(files) != 2 {
		t.Errorf("len(files) = %d, want 2 (notes.txt + unreferenced logo.png)", len(files))
	}
	if len(images) != 0 {
		t.Errorf("len(images) = %d, want 0", len(images))
	}

	htmlPayload := &gmailPart{
		MimeType: "multipart/related",
		Parts: []gmailPart{
			{PartID: "1", MimeType: "text/html", Body: &gmailBody{Data: b64(`<p>See <img src="cid:img1"> and <img src='cid:img1'> and <img src="cid:missing"></p>`)}},
			{PartID: "2", MimeType: "image/png", Filename: "pic.png", Headers: []gmailHeader{{Name: "Content-ID", Value: "<img1>"}}, Body: &gmailBody{Size: 42}},
		},
	}
	text, files, images, err = bodyAndFiles(htmlPayload, nil)
	if err != nil {
		t.Fatalf("html bodyAndFiles error = %v", err)
	}
	if !strings.Contains(text, "[image 1]") {
		t.Errorf("text = %q, want [image 1]", text)
	}
	if len(files) != 0 || len(images) != 1 || images[0].Name != "pic.png" {
		t.Errorf("files=%+v images=%+v", files, images)
	}

	wantErr := errors.New("fetch failed")
	fetchPayload := &gmailPart{
		MimeType: "text/plain",
		Body:     &gmailBody{AttachmentID: "att-1"},
	}
	if _, _, _, err = bodyAndFiles(fetchPayload, func(string) (string, error) { return "", wantErr }); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}

func TestExtractCIDsRenderHTMLAndCleanSpaces(t *testing.T) {
	html := `<style>body{color:red}</style><script>alert(1)</script><p>Hello&nbsp;<b>world</b> <img src="cid:a"> <img src='cid:b'> <img src="cid:a"> <img alt="Logo &amp; Co"> <img src="cid:unknown"></p>`
	cids := extractCIDs(html)
	if len(cids) != 3 || cids[0] != "a" || cids[1] != "b" || cids[2] != "unknown" {
		t.Fatalf("cids = %v", cids)
	}

	rendered := renderHTMLWithImages(html, []*gmailPart{
		{Headers: []gmailHeader{{Name: "Content-ID", Value: "<a>"}}},
		{Headers: []gmailHeader{{Name: "Content-ID", Value: "<b>"}}},
	})
	if strings.Contains(rendered, "alert(1)") || strings.Contains(rendered, "color:red") {
		t.Errorf("script/style leaked into %q", rendered)
	}
	for _, want := range []string{"Hello world", "[image 1]", "[image 2]", "Logo & Co"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered = %q, missing %q", rendered, want)
		}
	}

	if got := htmlToPlainText(""); got != "" {
		t.Errorf("htmlToPlainText empty = %q", got)
	}
	if got := cleanSpaces("  a \u00a0 b\r\n\r\n\r\n  c  \r d "); got != "a b\n\nc\nd" {
		t.Errorf("cleanSpaces = %q", got)
	}
}

func TestInternalDateUTC(t *testing.T) {
	if got := internalDateUTC("1700000000000"); got != "2023-11-14T22:13:20Z" {
		t.Errorf("valid internalDateUTC = %q", got)
	}
	if got := internalDateUTC("not-a-number"); got != "1970-01-01T00:00:00Z" {
		t.Errorf("invalid internalDateUTC = %q", got)
	}
}

func TestParseMessageAndChannelFromMessage(t *testing.T) {
	msg, err := parseMessage(gmailMessage{
		ID:           "m1",
		ThreadID:     "t1",
		LabelIDs:     []string{"INBOX", "CATEGORY_UPDATES"},
		InternalDate: "1700000000000",
		Snippet:      "Fallback &amp; snippet",
		Payload: &gmailPart{
			MimeType: "text/plain",
			Headers: []gmailHeader{
				{Name: "From", Value: "Alice <alice@example.com>"},
				{Name: "To", Value: "Bob <bob@example.com>, Alice <alice@example.com>"},
				{Name: "Subject", Value: "=?UTF-8?Q?Hello_Caf=C3=A9?="},
				{Name: "Message-ID", Value: " <m1@example.test> "},
			},
			Body: &gmailBody{Data: ""},
		},
	}, []string{"alice@example.com"}, nil)
	if err != nil {
		t.Fatalf("parseMessage error = %v", err)
	}
	if msg.Body != "Fallback & snippet" {
		t.Errorf("body = %q, want snippet fallback", msg.Body)
	}
	if msg.FromOwner {
		t.Error("expected FromOwner=false without the SENT label")
	}
	if msg.SourceClass != core.SourceClassOther {
		t.Errorf("SourceClass = %q, want other", msg.SourceClass)
	}
	if msg.Subject != "Hello Café" || msg.InternetMessageID != "<m1@example.test>" {
		t.Errorf("subject=%q messageID=%q", msg.Subject, msg.InternetMessageID)
	}

	sentMsg, err := parseMessage(gmailMessage{
		ID:       "m2",
		LabelIDs: []string{"SENT"},
		Payload:  &gmailPart{Headers: []gmailHeader{{Name: "From", Value: "Other <other@example.com>"}}},
	}, nil, nil)
	if err != nil {
		t.Fatalf("sent parseMessage error = %v", err)
	}
	if !sentMsg.FromOwner || sentMsg.ChannelRef != "m2" {
		t.Errorf("sentMsg FromOwner=%v ChannelRef=%q", sentMsg.FromOwner, sentMsg.ChannelRef)
	}

	ch := channelFromMessage(msg)
	if ch.Ref != "t1" || ch.Type != core.ChannelMail || ch.Title != "Hello Café" || len(ch.Members) != 2 {
		t.Fatalf("channelFromMessage = %+v", ch)
	}
}

func TestFromOwnerFollowsTheSentLabel(t *testing.T) {
	const owner = "camille@example.test"
	for _, c := range []struct {
		label string
		want  bool
	}{{"INBOX", false}, {"SENT", true}} {
		msg, err := parseMessage(gmailMessage{
			ID:       "m1",
			LabelIDs: []string{c.label},
			Payload:  &gmailPart{Headers: []gmailHeader{{Name: "From", Value: "Camille <" + owner + ">"}}},
		}, []string{owner}, nil)
		if err != nil {
			t.Fatalf("parseMessage: %v", err)
		}
		if msg.FromOwner != c.want {
			t.Errorf("%s: FromOwner=%v, want %v", c.label, msg.FromOwner, c.want)
		}
	}
}
