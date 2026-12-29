package m365

import (
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func makeRecipient(name, addr string) graphRecipient {
	var r graphRecipient
	r.Address.Name = name
	r.Address.Address = addr
	return r
}

func TestGraphAttachmentFileClampsNegativeSize(t *testing.T) {
	a := graphAttachment{ID: "att-1", Name: "report.pdf", ContentType: "application/pdf", Size: -42}
	got := a.file()
	if got.ID != "att-1" || got.Name != "report.pdf" || got.Type != "application/pdf" || got.Size != 0 {
		t.Fatalf("got %+v, want Size=0", got)
	}
	b := graphAttachment{ID: "att-2", Name: "note.txt", ContentType: "text/plain", Size: 128}
	if b.file().Size != 128 {
		t.Fatalf("got %d, want 128", b.file().Size)
	}
}

func TestGraphMailChannelRefAndNeedsAttachments(t *testing.T) {
	m := graphMail{ID: "item-1", ConversationID: "conv-1"}
	if got := m.channelRef(); got != "conv-1" {
		t.Errorf("channelRef with conversation: got %q, want conv-1", got)
	}
	m.ConversationID = ""
	if got := m.channelRef(); got != "item-1" {
		t.Errorf("channelRef fallback: got %q, want item-1", got)
	}
	if m.needsAttachments() {
		t.Error("plain mail without attachments should return false")
	}
	m.HasAttachments = true
	if !m.needsAttachments() {
		t.Error("mail with HasAttachments should return true")
	}
	inline := graphMail{Body: &graphBody{ContentType: "html", Content: `<img src="cid:abc123">`}}
	if !inline.needsAttachments() {
		t.Error("mail with cid image should return true")
	}
}

func TestIsOwnerAndRecipients(t *testing.T) {
	owner := core.SourceAccount{Addresses: []string{"owner@example.test"}}
	if !isOwner(owner, " OWNER@EXAMPLE.TEST ") {
		t.Error("expected trimmed case-insensitive match")
	}
	if isOwner(owner, " ") || isOwner(owner, "other@example.test") {
		t.Error("expected empty or non-matching address to return false")
	}
	m := graphMail{
		To: []graphRecipient{
			makeRecipient("Alice", "Alice@Example.test"),
			makeRecipient("Alice Dup", "alice@example.test"),
			makeRecipient("No Addr", ""),
			makeRecipient("", ""),
		},
		Cc: []graphRecipient{
			makeRecipient("Alice", "alice@example.test"),
			makeRecipient("Bob", "bob@example.test"),
		},
	}
	got := m.recipients()
	if len(got) != 4 {
		t.Fatalf("got %d recipients (%+v), want 4", len(got), got)
	}
	if got[0].Role != "to" || got[0].Mail != "alice@example.test" {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[1].Role != "to" || got[1].Name != "No Addr" || got[1].Mail != "" {
		t.Errorf("got[1] = %+v", got[1])
	}
	if got[2].Role != "cc" || got[2].Mail != "alice@example.test" {
		t.Errorf("got[2] = %+v", got[2])
	}
	if got[3].Role != "cc" || got[3].Mail != "bob@example.test" {
		t.Errorf("got[3] = %+v", got[3])
	}
}

func TestMeetingTypeResponseAndSourceClass(t *testing.T) {
	cases := []struct {
		m    graphMail
		want string
	}{
		{graphMail{Type: typeMail, MeetingMessageType: "meetingRequest"}, ""},
		{graphMail{Type: typeMeetingRequest}, "request"},
		{graphMail{Type: typeMeetingMail, MeetingMessageType: "meetingRequest"}, "request"},
		{graphMail{Type: typeMeetingMail, MeetingMessageType: "meetingCancelled"}, "cancel"},
		{graphMail{Type: typeMeetingMail, MeetingMessageType: "other"}, ""},
	}
	for _, tc := range cases {
		if got := tc.m.meetingType(); got != tc.want {
			t.Errorf("meetingType(%+v) = %q, want %q", tc.m, got, tc.want)
		}
	}
	respCases := []struct {
		m    graphMail
		want string
	}{
		{graphMail{Type: typeMail, ResponseType: "accepted"}, ""},
		{graphMail{Type: typeMeetingResponse, ResponseType: "Accepted"}, "accepted"},
		{graphMail{Type: typeMeetingResponse, MeetingMessageType: "meetingDeclined"}, "declined"},
		{graphMail{Type: typeMeetingResponse, MeetingMessageType: "meetingTentativelyAccepted"}, "tentative"},
		{graphMail{Type: typeMeetingResponse, MeetingMessageType: "meetingTenativelyAccepted"}, "tentative"},
		{graphMail{Type: typeMeetingResponse, Subject: "Accepted: Sync"}, "accepted"},
		{graphMail{Type: typeMeetingResponse, Subject: "Re: Hello"}, "unknown"},
	}
	for _, tc := range respCases {
		if got := tc.m.meetingResponse(); got != tc.want {
			t.Errorf("meetingResponse(%+v) = %q, want %q", tc.m, got, tc.want)
		}
	}
	if sourceClass(" Focused ") != core.SourceClassPrimary {
		t.Error("expected primary class for focused")
	}
	if sourceClass("other") != core.SourceClassOther {
		t.Error("expected other class for other")
	}
	if sourceClass("unknown") != "" {
		t.Error("expected empty class for unknown")
	}
}

func TestInstantAndUTCISO(t *testing.T) {
	if !instant("invalid").Equal(time.Unix(0, 0).UTC()) {
		t.Errorf("invalid instant = %v, want epoch", instant("invalid"))
	}
	if got := instant("2026-01-02T03:04:05Z"); got.Year() != 2026 || got.Month() != time.January {
		t.Errorf("valid instant = %v", got)
	}
	if got := utcISO("invalid"); got != "" {
		t.Errorf("invalid utcISO = %q, want empty", got)
	}
	if got := utcISO("2026-01-02T03:04:05Z"); got != "2026-01-02T03:04:05Z" {
		t.Errorf("valid utcISO = %q", got)
	}
}

func TestGraphMailMessageConversion(t *testing.T) {
	from := makeRecipient("Owner", "OWNER@EXAMPLE.TEST")
	m := graphMail{
		Type:              typeMeetingRequest,
		ID:                "item-9",
		ConversationID:    "conv-9",
		InternetMessageID: "<m9@example.test>",
		SentAt:            "2026-01-02T03:04:05Z",
		Subject:           "Planning",
		From:              &from,
		Preview:           "line1   line2",
		Class:             "focused",
		HasAttachments:    true,
	}
	owner := core.SourceAccount{Addresses: []string{"owner@example.test"}}
	details := mailDetails{
		listed: true,
		attachments: []graphAttachment{
			{ID: "att-1", Name: "doc.txt", ContentType: "text/plain", Size: 10, Inline: false},
			{ID: "att-2", Name: "pic.png", ContentType: "image/png", Size: 20, Inline: true},
		},
		event: &graphEventID{ID: " ev-1 ", ICalUID: " uid-1 "},
	}
	got := m.message(owner, true, details)
	if !got.FromOwner || got.ChannelRef != "conv-9" || got.ReceivedAt != "2026-01-02T03:04:05Z" {
		t.Fatalf("unexpected message metadata: %+v", got)
	}
	if got.Body != "line1 line2" || got.SourceClass != core.SourceClassPrimary || got.MeetingType != "request" {
		t.Errorf("unexpected body/class/meeting: %+v", got)
	}
	if !got.HasAttachments || len(got.Attachments) != 1 || got.Attachments[0].ID != "att-1" {
		t.Errorf("unexpected attachments: %+v", got.Attachments)
	}
	if got.EventRef != "ev-1" || got.ICalUID != "uid-1" {
		t.Errorf("unexpected event refs: %q %q", got.EventRef, got.ICalUID)
	}
	notOwner := m.message(owner, false, mailDetails{})
	if notOwner.FromOwner {
		t.Error("expected FromOwner=false when mayBeOwner is false")
	}
}
