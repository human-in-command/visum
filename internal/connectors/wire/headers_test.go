// The typed mail fields, header by header (visum#811), on fictional values.
package wire

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func parseOne(pairs ...string) core.SourceMailFacts {
	list := []Header{}
	for i := 0; i+1 < len(pairs); i += 2 {
		list = append(list, Header{pairs[i], pairs[i+1]})
	}
	return ParseMailFacts(list, MailFactsOptions{})
}

func TestMailFactsPerHeader(t *testing.T) {
	kind := func(f core.SourceMailFacts) string { return f.Kind }
	auto := func(f core.SourceMailFacts) string { return f.AutoSubmitted }
	prec := func(f core.SourceMailFacts) string { return f.Precedence }
	list := func(f core.SourceMailFacts) string { return f.ListID }
	unsub := func(f core.SourceMailFacts) string { return f.Unsubscribe }
	imp := func(f core.SourceMailFacts) string { return f.Importance }
	dmarc := func(f core.SourceMailFacts) string { return f.DMARC }
	reply := func(f core.SourceMailFacts) string { return f.InReplyTo }
	cases := []struct {
		field   func(core.SourceMailFacts) string
		want    string
		headers []string
	}{
		{kind, "ordinary", nil},
		{kind, "delivery_report", []string{"Content-Type", "multipart/report;\r\n report-type=delivery-status; boundary=x"}},
		{kind, "read_report", []string{"Content-Type", "multipart/report; report-type=disposition-notification; boundary=x"}},
		{kind, "invitation", []string{"Content-Type", "text/calendar; method=REQUEST"}},
		{kind, "auto_reply", []string{"Auto-Submitted", "auto-replied"}},
		{kind, "auto_reply", []string{"X-Autoreply", "yes"}},
		{auto, "absent", nil},
		{auto, "no", []string{"auto-submitted", "No"}},
		{auto, "auto_generated", []string{"Auto-Submitted", "auto-generated (rule); owner-email=a@example.com"}},
		{auto, "other", []string{"Auto-Submitted", "sometimes"}},
		{prec, "absent", nil},
		{prec, "bulk", []string{"Precedence", "Bulk"}},
		{prec, "list", []string{"Precedence", "list"}},
		{prec, "junk", []string{"Precedence", "junk"}},
		{prec, "other", []string{"Precedence", "first-class"}},
		{list, "news.fixture.example", []string{"List-Id", "=?utf-8?q?Fixture_news?=\r\n <News.Fixture.Example>"}},
		{list, "news.fixture.example", []string{"List-Id", "news.fixture.example"}},
		{list, "", []string{"List-Id", "<https://fixture.example/list>"}},
		{list, "", []string{"List-Id", "Just a phrase"}},
		{unsub, "none", nil},
		{unsub, "link", []string{"List-Unsubscribe", "<mailto:leave@fixture.example>"}},
		{unsub, "link", []string{"List-Unsubscribe", "<mailto:leave@fixture.example>", "List-Unsubscribe-Post", "List-Unsubscribe=One-Click"}},
		{unsub, "one_click", []string{"List-Unsubscribe", "<https://fixture.example/u>", "List-Unsubscribe-Post", "List-Unsubscribe=One-Click"}},
		{imp, "absent", nil},
		{imp, "high", []string{"Importance", "High"}},
		{imp, "high", []string{"X-Priority", "1 (Highest)"}},
		{imp, "low", []string{"Priority", "non-urgent"}},
		{imp, "other", []string{"Importance", "extreme"}},
		{dmarc, "absent", nil},
		{dmarc, "pass", []string{"Authentication-Results", "mx.example.net;\r\n dkim=pass; dmarc=pass (p=REJECT) header.from=fixture.example"}},
		{dmarc, "pass", []string{"Authentication-Results", "spf=pass smtp.mailfrom=fixture.example; dmarc=pass action=none"}},
		{dmarc, "fail", []string{"Authentication-Results", "mx.example.net; dmarc=fail", "Authentication-Results", "mx.example.net; dmarc=pass"}},
		{dmarc, "none", []string{"Authentication-Results", "mx.example.net; dmarc=temperror"}},
		{dmarc, "absent", []string{"Authentication-Results", `mx.example.net; spf=pass smtp.mailfrom="a;dmarc=pass"@x.example (b; dmarc=pass)`}},
		{dmarc, "absent", []string{"Authentication-Results", "mx.example.net; dmarc=pass; dmarc=fail"}},
		{reply, "<one@fixture.example>", []string{"In-Reply-To", "<one@fixture.example> <two@fixture.example>"}},
		{reply, "", []string{"In-Reply-To", "your message of yesterday"}},
		{reply, "", []string{"In-Reply-To", "<https://fixture.example/m>"}},
		{reply, "<two@fixture.example>", []string{"In-Reply-To", "<https://fixture.example/m> <two@fixture.example>"}},
	}
	for _, tc := range cases {
		if got := tc.field(parseOne(tc.headers...)); got != tc.want {
			t.Errorf("%q: got %q want %q", tc.headers, got, tc.want)
		}
	}
	if !parseOne("Disposition-Notification-To", "a@fixture.example").ReadReceiptRequested {
		t.Error("read receipt requested")
	}
}

func TestMailFactsNamedAuthServer(t *testing.T) {
	list := []Header{
		{"Authentication-Results", "other.example; dmarc=pass"},
		{"Authentication-Results", "mx.example.net 1; dmarc=fail"},
	}
	if got := ParseMailFacts(list, MailFactsOptions{AuthServID: "MX.example.net"}).DMARC; got != "fail" {
		t.Fatalf("the named server: %q", got)
	}
	if got := ParseMailFacts(list[:1], MailFactsOptions{AuthServID: "mx.example.net"}).DMARC; got != "absent" {
		t.Fatalf("no header of the named server: %q", got)
	}
}

func TestMailFactsForgeReasons(t *testing.T) {
	github := func(cc string) string {
		return parseOne("From", "Fixture <notifications@github.com>", "Cc", cc).NotificationReason
	}
	for sent, want := range map[string]string{
		"assign": "assigned", "author": "author", "ci_activity": "ci_activity", "comment": "comment",
		"manual": "manual", "mention": "mentioned", "push": "push", "review_requested": "review_requested",
		"security_alert": "security_alert", "state_change": "state_change", "subscribed": "subscribed",
		"team_mention": "team_mention", "your_activity": "own_activity", "brand_new": "other",
	} {
		cc := "Repo <repo@noreply.github.com>, " + sent + " <" + sent + "@noreply.github.com>"
		if got := github(cc); got != want {
			t.Errorf("github %s: %q", sent, got)
		}
	}
	if got := parseOne("From", "a@fixture.example", "Cc", "mention@noreply.github.com").NotificationReason; got != "absent" {
		t.Errorf("a copied address from another sender: %q", got)
	}
	for _, sent := range []string{"own_activity", "assigned", "review_requested", "mentioned", "subscribed",
		"alert_triggered", "alert_acknowledged", "alert_resolved", "alert_ignored", "incident_triggered",
		"incident_acknowledged", "incident_resolved", "incident_ignored"} {
		if got := parseOne("X-GitLab-NotificationReason", sent).NotificationReason; got != sent {
			t.Errorf("gitlab %s: %q", sent, got)
		}
	}
	if got := parseOne("X-GitLab-NotificationReason", "brand_new").NotificationReason; got != "other" {
		t.Errorf("unknown gitlab reason: %q", got)
	}
}

// Subjects and body parts change nothing, and no URL or raw value is kept.
func TestMailFactsReadNeitherSubjectNorBody(t *testing.T) {
	headers := []string{
		"List-Id", "Secret phrase <list.fixture.example>", "List-Unsubscribe", "<https://fixture.example/u?t=1>",
		"Reply-To", "https://fixture.example <desk@fixture.example>", "Sender", "desk@fixture.example",
		"Bcc", "a@fixture.example, a@fixture.example",
	}
	plain := parseOne(headers...)
	noisy := parseOne(append(headers, "Subject", "Auto-Submitted: auto-replied dmarc=pass",
		"Body", "List-Id: <evil.example>", "Content-Description", "urgent")...)
	if !reflect.DeepEqual(plain, noisy) {
		t.Fatalf("subject or body read: %+v %+v", plain, noisy)
	}
	kept := []string{plain.ListID, plain.Unsubscribe, plain.InReplyTo}
	for _, address := range plain.Addresses {
		kept = append(kept, address.Name, address.Mail)
	}
	if slices.ContainsFunc(kept, func(s string) bool {
		return strings.Contains(s, "://") || strings.Contains(s, "phrase")
	}) {
		t.Fatalf("a URL or a raw value is kept: %q", kept)
	}
	if len(plain.Addresses) != 3 || plain.Addresses[0].Role != "sender" || plain.Addresses[1].Role != "reply_to" ||
		plain.Addresses[2].Role != "bcc" {
		t.Fatalf("address roles: %+v", plain.Addresses)
	}
}
