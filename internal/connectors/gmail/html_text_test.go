package gmail

import (
	"strings"
	"testing"
)

func TestHTMLMailText(t *testing.T) {
	const source = "<head><title>Hidden</title></head><!-- a > b --><!--[if mso]>Hidden<![endif]--><table><tr><td>Total</td><td>42 EUR</td></tr></table><p>A wrapped\nsentence.</p><img alt=\"Chart\"><style><table><tr><td><p>Hello,</p><p>Your order has shipped.<br>See you.</p></td></tr></table>"
	const want = "Total 42 EUR\nA wrapped sentence.\nChart\nHello,\nYour order has shipped.\nSee you."
	part := textPart("html", "text/html", source)
	body, _, _, err := bodyAndFiles(&part, nil)
	if err != nil {
		t.Fatal(err)
	}
	if body != want {
		t.Errorf("message body = %q, want %q", body, want)
	}
	if got := htmlToPlainText("<p>Hello,<br>see you.</p>"); got != "Hello,\nsee you." {
		t.Errorf("outgoing plain body = %q", got)
	}
}

func TestHTMLMailHiddenInboundAndCleanOutbound(t *testing.T) {
	part := textPart("html", "text/html", `<div style="display:none">Secret</div><p>Hello</p>`)
	body, _, _, err := bodyAndFiles(&part, nil)
	if err != nil {
		t.Fatal(err)
	}
	if body != "[hidden in HTML: Secret]\nHello" {
		t.Errorf("inbound body = %q", body)
	}
	built, err := buildOutgoingMIME(outgoingMIMEInput{
		To:       []string{"recipient@example.test"},
		Subject:  "Reply",
		HTMLBody: `<p>Hello</p><span style="display:none">note</span>`,
	}, mimeTranslator(t, "en"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(built), "[hidden in HTML:") {
		t.Errorf("outgoing MIME must not contain hidden markers: %s", string(built))
	}
}
