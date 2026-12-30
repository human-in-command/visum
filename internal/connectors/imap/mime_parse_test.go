package imap

import (
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestInternalDomain(t *testing.T) {
	cases := []struct {
		addr string
		want string
	}{
		{"no-at-sign", ""},
		{"user@gmail.com", ""},
		{"User@Example.ORG ", "example.org"},
	}
	for _, tc := range cases {
		if got := InternalDomain(tc.addr); got != tc.want {
			t.Errorf("InternalDomain(%q) = %q, want %q", tc.addr, got, tc.want)
		}
	}
}

func TestHTMLToTextAndNormalizeSubject(t *testing.T) {
	html := `<style>body{color:red}</style><script>alert(1)</script><p>Hello &amp; welcome<br/>Line 2</p><img alt="Chart" src="x.png">`
	got := HTMLToText(html)
	if !strings.Contains(got, "Hello & welcome\nLine 2") || !strings.Contains(got, "Chart") || strings.Contains(got, "alert") || strings.Contains(got, "color:red") {
		t.Fatalf("unexpected HTMLToText: %q", got)
	}
	if got := NormalizeSubject("Re: Fwd: fw: TR: Aw: Sv:   Quarterly   Plan  "); got != "quarterly plan" {
		t.Errorf("NormalizeSubject = %q, want %q", got, "quarterly plan")
	}
}

func TestThreadRefPrecedence(t *testing.T) {
	all := mail.Header{
		"References":  {"<ref1@example.test> <ref2@example.test>"},
		"In-Reply-To": {"<reply@example.test>"},
		"Message-Id":  {"<id@example.test>"},
	}
	if ThreadRef(all, "S") != ThreadRef(mail.Header{"References": {"<ref1@example.test>"}}, "X") {
		t.Error("References first entry should win")
	}
	if ThreadRef(mail.Header{"In-Reply-To": {"<reply@example.test>"}, "Message-Id": {"<id@example.test>"}}, "S") != ThreadRef(mail.Header{"In-Reply-To": {"<reply@example.test>"}}, "X") {
		t.Error("In-Reply-To should win over Message-ID")
	}
	if ThreadRef(mail.Header{"Message-Id": {"<id@example.test>"}}, "S") != ThreadRef(mail.Header{"Message-Id": {"<id@example.test>"}}, "X") {
		t.Error("Message-ID should win over subject")
	}
	if ThreadRef(mail.Header{}, "Re: Hello") != ThreadRef(mail.Header{}, "hello") {
		t.Error("normalized subject should match")
	}
	if !strings.HasPrefix(ThreadRef(mail.Header{}, ""), "thread:") {
		t.Error("empty fallback should still return thread ref")
	}
}

func TestParseAddressList(t *testing.T) {
	if got := parseAddressList("   "); got != nil {
		t.Fatalf("empty input: got %+v, want nil", got)
	}
	got := parseAddressList(`=?UTF-8?Q?Ren=C3=A9?= <rene@example.test>, bad-entry, <plain@example.test>, RENE@example.test`)
	if len(got) != 2 {
		t.Fatalf("got %d addresses (%+v), want 2", len(got), got)
	}
	if got[0].Name != "René" || got[0].Mail != "rene@example.test" {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[1].Name != "plain@example.test" || got[1].Mail != "plain@example.test" {
		t.Errorf("got[1] = %+v", got[1])
	}
}

func TestExtractMIMEPartsAndAttachments(t *testing.T) {
	plainAndHTML := "From: alice@example.test\r\n" +
		"To: bob@example.test\r\n" +
		"Cc: carol@example.test\r\n" +
		"Subject: Quarterly Review\r\n" +
		"Date: Fri, 02 Jan 2026 03:04:05 +0000\r\n" +
		"Message-ID: <one@example.test>\r\n" +
		"Content-Type: multipart/mixed; boundary=outer\r\n\r\n" +
		"--outer\r\n" +
		"Content-Type: multipart/alternative; boundary=inner\r\n\r\n" +
		"--inner\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"Plain body wins\r\n" +
		"--inner\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n\r\n" +
		"<p>HTML fallback</p>\r\n" +
		"--inner--\r\n" +
		"--outer\r\n" +
		"Content-Type: text/calendar; charset=utf-8\r\n\r\n" +
		"BEGIN:VCALENDAR\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:cal-1\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n" +
		"--outer\r\n" +
		"Content-Type: text/plain\r\n" +
		"Content-Disposition: attachment; filename=\"notes.txt\"\r\n\r\n" +
		"attached text\r\n" +
		"--outer--\r\n"

	fallback := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	parsed, err := parseMessage("item-1", []byte(plainAndHTML), nil, []string{"alice@example.test"}, "", fallback, false, true)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if !parsed.FromOwner || parsed.Body != "Plain body wins" || !parsed.HasAttachments {
		t.Errorf("unexpected parsed message: %+v", parsed)
	}
	if parsed.ReceivedAt != "2026-01-02T03:04:05Z" || parsed.ICalUID != "cal-1" || parsed.MeetingType != "request" {
		t.Errorf("unexpected date/ical: received=%q uid=%q type=%q", parsed.ReceivedAt, parsed.ICalUID, parsed.MeetingType)
	}
	if len(parsed.Recipients) != 2 || parsed.Recipients[0].Role != "to" || parsed.Recipients[1].Role != "cc" {
		t.Errorf("unexpected recipients: %+v", parsed.Recipients)
	}

	files, payloads, err := ExtractAttachments([]byte(plainAndHTML))
	if err != nil || len(files) != 1 || string(payloads[files[0].ID]) != "attached text" {
		t.Fatalf("ExtractAttachments: files=%+v err=%v", files, err)
	}

	htmlOnly := extractMIMEParts("multipart/alternative; boundary=b", "", "", []byte(
		"--b\r\nContent-Type: text/plain\r\n\r\n   \r\n--b\r\nContent-Type: text/html\r\n\r\n<p>Only HTML</p>\r\n--b--\r\n",
	), false)
	if htmlOnly.body != "Only HTML" {
		t.Errorf("HTML fallback body = %q, want Only HTML", htmlOnly.body)
	}

	if got := parseDateUTC("not-a-date", fallback); got != "2025-01-01T00:00:00Z" {
		t.Errorf("parseDateUTC fallback = %q", got)
	}
	if _, err := ParseMessage("item-bad", []byte("not-rfc5322"), nil, nil, "", fallback); err == nil {
		t.Error("expected error for invalid RFC 5322 in ParseMessage")
	}
	if _, _, err := ExtractAttachments([]byte("not-rfc5322")); err == nil {
		t.Error("expected error for invalid RFC 5322 in ExtractAttachments")
	}
}
