package imap

import (
	"bytes"
	"net/mail"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestParseMessageHTMLAltICalAndThread(t *testing.T) {
	raw := strings.Join([]string{
		"From: =?utf-8?q?Claire_Dupont?= <claire@partner.example>",
		"To: Owner <owner@company.example>, owner@company.example",
		"Cc: Bob <bob@partner.example>",
		"Subject: =?utf-8?q?Re:_Projet_=C3=A9t=C3=A9?=",
		"Date: Thu, 15 Jan 2026 10:30:00 +0100",
		"Message-ID: <m2@partner.example>",
		"In-Reply-To: <m1@partner.example>",
		"References: <m0@partner.example> <m1@partner.example>",
		"Content-Type: multipart/mixed; boundary=\"mix\"",
		"",
		"--mix",
		"Content-Type: multipart/alternative; boundary=\"alt\"",
		"",
		"--alt",
		"Content-Type: text/plain; charset=\"utf-8\"",
		"",
		"   ",
		"--alt",
		"Content-Type: text/html; charset=\"iso-8859-1\"",
		"",
		"<html><script>bad()</script><p>Bonjour <img src=\"cid:1\" alt=\"Logo\">!</p><p>Ligne 2</p></html>",
		"--alt--",
		"--mix",
		"Content-Type: text/calendar; charset=\"utf-8\"",
		"",
		"BEGIN:VCALENDAR\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nBEGIN:VALARM\r\nUID:alarm-uid-ignored\r\nEND:VALARM\r\nUID:event-uid-123\r\nEND:VEVENT\r\nEND:VCALENDAR",
		"--mix",
		"Content-Type: application/pdf; name=\"=?utf-8?q?devis_=C3=A9t=C3=A9.pdf?=\"",
		"Content-Transfer-Encoding: base64",
		"Content-Disposition: attachment; filename=\"=?utf-8?q?devis_=C3=A9t=C3=A9.pdf?=\"",
		"",
		"JVBERi0xLjQK",
		"--mix--",
	}, "\r\n")

	now := time.Date(2026, 1, 15, 9, 30, 0, 0, time.UTC)
	msg, err := ParseMessage("INBOX:10", []byte(raw), nil, []string{"owner@company.example"}, "", now)
	if err != nil {
		t.Fatalf("parse message: %v", err)
	}
	if msg.ReceivedAt != "2026-01-15T09:30:00Z" {
		t.Errorf("received_at = %q", msg.ReceivedAt)
	}
	if msg.Subject != "Re: Projet été" {
		t.Errorf("subject = %q", msg.Subject)
	}
	if msg.Author.Name != "Claire Dupont" || msg.Author.Mail != "claire@partner.example" {
		t.Errorf("author = %+v", msg.Author)
	}
	if msg.FromOwner {
		t.Error("expected FromOwner=false")
	}
	if !strings.Contains(msg.Body, "Bonjour  Logo !") || strings.Contains(msg.Body, "bad()") {
		t.Errorf("body = %q", msg.Body)
	}
	if msg.ICalUID != "event-uid-123" || msg.MeetingType != "request" {
		t.Errorf("ical = %q / %q", msg.ICalUID, msg.MeetingType)
	}
	if !msg.HasAttachments || len(msg.Attachments) != 1 {
		t.Fatalf("attachments = %+v", msg.Attachments)
	}
	if msg.Attachments[0].Name != "devis été.pdf" || msg.Attachments[0].Size != 9 {
		t.Errorf("attachment = %+v", msg.Attachments[0])
	}
	if len(msg.Recipients) != 2 {
		t.Errorf("expected deduplicated recipients, got %+v", msg.Recipients)
	}

	rootHdr := mail.Header{"Message-Id": {"<m0@partner.example>"}}
	if got, want := msg.ConversationRef, ThreadRef(rootHdr, "Projet été"); got != want {
		t.Errorf("thread ref mismatch: got %q, want %q", got, want)
	}
}

func TestBuildMIMEStripBccAndReadBack(t *testing.T) {
	now := time.Date(2026, 1, 15, 9, 30, 0, 0, time.UTC)
	raw, err := BuildMIME(BuildMIMEInput{
		From:     "owner@company.example",
		To:       []string{"claire@partner.example"},
		Cc:       []string{"bob@partner.example"},
		Bcc:      []string{"archive@company.example"},
		Subject:  "Réponse contrat",
		HTMLBody: "<p>Bonjour,<br>C'est validé.</p>",
		Files: []core.OutgoingFile{
			{Name: "résumé.txt", Type: "text/plain", Content: []byte("hello")},
		},
		ExtraHeaders: map[string]string{"In-Reply-To": "<m1@partner.example>"},
		Date:         now,
	})
	if err != nil {
		t.Fatalf("build mime: %v", err)
	}
	parsed, err := ReadBackMIME(raw)
	if err != nil {
		t.Fatalf("read back mime: %v", err)
	}
	if !slices.Equal(parsed.To, []string{"claire@partner.example"}) ||
		!slices.Equal(parsed.Cc, []string{"bob@partner.example"}) ||
		!slices.Equal(parsed.Bcc, []string{"archive@company.example"}) {
		t.Errorf("parsed recipients = %+v", parsed)
	}
	if parsed.Subject != "Réponse contrat" {
		t.Errorf("subject = %q", parsed.Subject)
	}
	if len(parsed.Files) != 1 || parsed.Files[0].Name != "résumé.txt" || parsed.Files[0].Size != 5 {
		t.Errorf("files = %+v", parsed.Files)
	}

	delivered := StripBccHeader(raw)
	if bytes.Contains(delivered, []byte("archive@company.example")) {
		t.Error("Bcc address leaked into stripped SMTP payload")
	}
	parsedDelivered, err := ReadBackMIME(delivered)
	if err != nil {
		t.Fatalf("read back stripped mime: %v", err)
	}
	if len(parsedDelivered.Bcc) != 0 {
		t.Errorf("expected empty Bcc after strip, got %v", parsedDelivered.Bcc)
	}
	if !slices.Equal(parsedDelivered.To, parsed.To) || !slices.Equal(parsedDelivered.Cc, parsed.Cc) {
		t.Errorf("To/Cc altered by StripBccHeader: %+v", parsedDelivered)
	}
}

func TestInternalDomainAndUIDMath(t *testing.T) {
	if d := InternalDomain("user@fastmail.com"); d != "" {
		t.Errorf("fastmail should not be internal: %q", d)
	}
	if d := InternalDomain("user@company.example"); d != "company.example" {
		t.Errorf("company domain = %q", d)
	}

	known, renumbered := KnownUIDs([]string{"INBOX;UIDVALIDITY=7:10", "INBOX;UIDVALIDITY=7:11"}, "INBOX", "7")
	if renumbered || len(known) != 2 || !known[10] || !known[11] {
		t.Fatalf("known = %v, renumbered = %v", known, renumbered)
	}
	known2, renumbered2 := KnownUIDs([]string{"INBOX;UIDVALIDITY=7:10"}, "INBOX", "8")
	if !renumbered2 || len(known2) != 0 {
		t.Fatalf("expected renumbered=true, got %v / %v", known2, renumbered2)
	}
	toRead, floor := UIDsToRead([]int{1, 2, 8, 9, 10}, nil, true, 3)
	if !slices.Equal(toRead, []int{8, 9, 10}) || floor != 2 {
		t.Errorf("initial UIDsToRead = %v, floor = %d", toRead, floor)
	}
	seen := NextSeenUIDs(map[int]bool{8: true, 9: true}, []int{10}, 2, 3)
	if !slices.Equal(seen, []int{10, 9, 8}) {
		t.Errorf("NextSeenUIDs = %v", seen)
	}
}

func TestRenumberedFolderIsAGap(t *testing.T) {
	gap := renumberedGap("INBOX")
	if gap.Channel != "INBOX" || gap.Reason != core.GapUIDValidityReset || gap.From != "" || gap.To != "" {
		t.Fatalf("renumberedGap = %+v", gap)
	}
	if !core.ValidGapReason(gap.Reason) {
		t.Fatalf("the reason %q is not a gap code", gap.Reason)
	}
}
