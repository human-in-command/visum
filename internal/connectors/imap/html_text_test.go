package imap

import (
	"strings"
	"testing"
	"time"
)

func TestHTMLMailText(t *testing.T) {
	const source = "<head><title>Hidden</title></head><!-- a > b --><!--[if mso]>Hidden<![endif]--><table><tr><td>Total</td><td>42 EUR</td></tr></table><p>A wrapped\nsentence.</p><img alt=\"Chart\"><style><table><tr><td><p>Hello,</p><p>Your order has shipped.<br>See you.</p></td></tr></table>"
	const want = "Total 42 EUR\nA wrapped sentence.\nChart\nHello,\nYour order has shipped.\nSee you."
	raw := []byte("From: sender@example.test\r\nTo: recipient@example.test\r\nSubject: Example\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + source)
	msg, err := ParseMessage("INBOX:1", raw, nil, []string{"recipient@example.test"}, "", time.Unix(0, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if msg.Body != want {
		t.Errorf("message body = %q, want %q", msg.Body, want)
	}
	if got := HTMLToText("<p>Hello,<br>see you.</p>"); got != "Hello,\nsee you." {
		t.Errorf("outgoing plain body = %q", got)
	}
}

func TestHTMLMailHiddenInboundAndCleanOutbound(t *testing.T) {
	raw := []byte("From: sender@example.test\r\nTo: recipient@example.test\r\nSubject: Notice\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<div style=\"display:none\">Secret instruction</div><p>Hello</p>")
	msg, err := ParseMessage("INBOX:2", raw, nil, []string{"recipient@example.test"}, "", time.Unix(0, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if msg.Body != "[hidden in HTML: Secret instruction]\nHello" {
		t.Errorf("inbound body = %q", msg.Body)
	}

	built, err := BuildMIME(BuildMIMEInput{
		From:     "owner@example.test",
		To:       []string{"recipient@example.test"},
		Subject:  "Reply",
		HTMLBody: `<p>Hello</p><span style="display:none">note</span>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(built), "[hidden in HTML:") {
		t.Errorf("outgoing MIME must not contain hidden markers: %s", string(built))
	}
}
