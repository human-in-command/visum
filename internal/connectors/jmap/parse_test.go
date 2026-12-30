package jmap

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestParseReferencesAndIDs(t *testing.T) {
	if !isValidID("M-123_abc") {
		t.Fatalf("expected valid ID")
	}
	for _, bad := range []string{"", "../secret", "a/b", "a?b", "a#b", "a b", "a\nb"} {
		if isValidID(bad) {
			t.Fatalf("expected invalid ID for %q", bad)
		}
	}

	if got := channelRef("T1", "M1"); got != "jmap:thread:T1" {
		t.Fatalf("channelRef = %q", got)
	}
	if got := channelRef("", "M1"); got != "jmap:mail:M1" {
		t.Fatalf("channelRef fallback = %q", got)
	}
	if id, ok := parseMessageRef("jmap:M1"); !ok || id != "M1" {
		t.Fatalf("parseMessageRef = %q, %t", id, ok)
	}
	if _, ok := parseMessageRef("jmap:thread:T1"); ok {
		t.Fatalf("expected parseMessageRef to reject thread ref")
	}
	if isThread, id, ok := parseConversationRef("jmap:thread:T1"); !ok || !isThread || id != "T1" {
		t.Fatalf("parseConversationRef thread = %t, %q, %t", isThread, id, ok)
	}
	if isThread, id, ok := parseConversationRef("jmap:M1"); !ok || isThread || id != "M1" {
		t.Fatalf("parseConversationRef mail = %t, %q, %t", isThread, id, ok)
	}
}

func TestNormalizeEmail(t *testing.T) {
	roles := map[string]string{
		"mb-inbox": "inbox",
		"mb-junk":  "junk",
	}
	em := jmapEmail{
		ID:         "M1",
		ThreadID:   "T1",
		MailboxIDs: map[string]bool{"mb-inbox": true},
		Keywords:   map[string]bool{"$seen": true, "$flagged": true},
		ReceivedAt: "2026-01-15T10:00:00+02:00",
		MessageID:  []string{"<m1@example.test>"},
		InReplyTo:  []string{"<m0@example.test>"},
		From:       []jmapAddress{{Name: "Camille", Email: "Camille@Example.Test"}},
		To:         []jmapAddress{{Name: "Alex", Email: "Alex@Example.Test"}},
		Subject:    "Hello",
		HTMLBody:   []jmapBodyPart{{PartID: "h1", Type: "text/html"}},
		BodyValues: map[string]jmapBodyValue{"h1": {Value: "<p>Hi <b>Alex</b></p>"}},
		Attachments: []jmapBodyPart{
			{BlobID: "B1", Name: "../quote.pdf", Type: "application/pdf", Size: 42},
		},
	}
	msg := normalizeEmail(em, []string{"camille@example.test"}, roles)
	if msg.Ref != "jmap:M1" || msg.ChannelRef != "jmap:thread:T1" {
		t.Fatalf("unexpected refs: %+v", msg)
	}
	if msg.FromOwner {
		t.Fatalf("expected FromOwner=false in the inbox")
	}
	if msg.ReceivedAt != "2026-01-15T08:00:00Z" {
		t.Fatalf("unexpected ReceivedAt: %s", msg.ReceivedAt)
	}
	if msg.Body != "Hi Alex" {
		t.Fatalf("unexpected Body: %q", msg.Body)
	}
	if msg.SourceClass != core.SourceClassPrimary {
		t.Fatalf("unexpected SourceClass: %s", msg.SourceClass)
	}
	if msg.Read == nil || !*msg.Read {
		t.Fatalf("expected Read=true")
	}
	if msg.MailFacts == nil || !msg.MailFacts.Flagged || msg.MailFacts.InReplyTo != "<m0@example.test>" {
		t.Fatalf("unexpected MailFacts: %+v", msg.MailFacts)
	}
	if len(msg.Attachments) != 1 || msg.Attachments[0].ID != "B1" || msg.Attachments[0].Name != "quote.pdf" {
		t.Fatalf("unexpected Attachments: %+v", msg.Attachments)
	}

	em.From = []jmapAddress{{Name: "Camille", Email: "impostor@example.test"}}
	em.MailboxIDs = map[string]bool{"mb-junk": true}
	junkMail := normalizeEmail(em, []string{"camille@example.test"}, roles)
	if junkMail.FromOwner {
		t.Fatalf("FromOwner must never match display name")
	}
	if junkMail.SourceClass != core.SourceClassOther {
		t.Fatalf("expected SourceClassOther for junk, got %s", junkMail.SourceClass)
	}
}

func TestExtractBodyConvertsHTMLListedAsText(t *testing.T) {
	values := map[string]jmapBodyValue{
		"p1": {Value: "Plain <kept>"},
		"h1": {Value: "<style>p{}</style><p>Hi <b>Alex</b> &amp; team</p>"},
		"h2": {Value: "<style>p{}</style>"},
	}
	for _, c := range []struct {
		name  string
		parts []jmapBodyPart
		want  string
	}{
		{"html only", []jmapBodyPart{{PartID: "h1", Type: "text/html"}}, "Hi Alex & team"},
		{"html with parameters", []jmapBodyPart{{PartID: "h1", Type: " Text/HTML; charset=utf-8"}}, "Hi Alex & team"},
		{"plain then html", []jmapBodyPart{{PartID: "p1", Type: "text/plain"}, {PartID: "h1", Type: "text/html"}}, "Plain <kept>\n\nHi Alex & team"},
		{"html without text", []jmapBodyPart{{PartID: "h2", Type: "text/html"}}, "Preview"},
	} {
		if got := extractBody(jmapEmail{TextBody: c.parts, BodyValues: values, Preview: "Preview"}); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFromOwnerFollowsTheSentMailbox(t *testing.T) {
	roles := mailboxRolesMap([]jmapMailbox{{ID: "mb-inbox", Role: "inbox"}, {ID: "mb-sent", Role: "Sent"}})
	for _, c := range []struct {
		mailbox string
		want    bool
	}{{"mb-inbox", false}, {"mb-sent", true}} {
		msg := normalizeEmail(jmapEmail{
			ID:         "M1",
			MailboxIDs: map[string]bool{c.mailbox: true},
			From:       []jmapAddress{{Email: "camille@example.test"}},
		}, []string{"camille@example.test"}, roles)
		if msg.FromOwner != c.want {
			t.Errorf("%s: FromOwner=%v, want %v", c.mailbox, msg.FromOwner, c.want)
		}
	}
}
