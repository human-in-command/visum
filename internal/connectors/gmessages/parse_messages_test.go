package gmessages

import (
	"testing"
)

func TestAttachmentHelpers(t *testing.T) {
	if got := attachmentName("", "part-alpha"); got != "attachment-part-alpha" {
		t.Fatalf("fallback attachmentName got %q", got)
	}
	if got := attachmentName("../notes.pdf", "part-alpha"); got != "notes.pdf" {
		t.Fatalf("named attachmentName got %q", got)
	}
	if got := attachmentType("image/png", "photo.bin"); got != "image/png" {
		t.Fatalf("declared attachmentType got %q", got)
	}
	if got := attachmentType("", "doc.txt"); got != "text/plain" {
		t.Fatalf("guessed attachmentType got %q", got)
	}
	if got := attachmentType("", "archive.unknownext"); got != "application/octet-stream" {
		t.Fatalf("default attachmentType got %q", got)
	}

	files := attachmentFiles(map[string]any{
		"attachments": []any{
			map[string]any{"id": "", "filename": "skip.txt"},
			map[string]any{"id": "part-a", "filename": "clip.txt", "size": float64(-5)},
			map[string]any{"id": "part-b", "filename": "report.pdf", "mime_type": "application/pdf", "size": float64(42)},
		},
	}, "conv-a", "entry-a")
	if len(files) != 2 {
		t.Fatalf("expected 2 attachment files, got %+v", files)
	}
	if files[0].ID != "conv-a::entry-a::part-a" || files[0].Size != 0 || files[0].Type != "text/plain" {
		t.Fatalf("unexpected first file: %+v", files[0])
	}
	if files[1].ID != "conv-a::entry-a::part-b" || files[1].Size != 42 || files[1].Type != "application/pdf" {
		t.Fatalf("unexpected second file: %+v", files[1])
	}
}

func TestMessageFiltersAndSenderFallback(t *testing.T) {
	p := phoneReader{}
	if _, ok := p.message(nil, nil, "conv-a"); ok {
		t.Fatal("nil raw message should be skipped")
	}
	for _, tc := range []map[string]any{
		{"id": "gm:a", "is_tombstone": true, "timestamp": "2026-01-15T09:00:00Z"},
		{"id": "gm:b", "is_deleted": true, "timestamp": "2026-01-15T09:00:00Z"},
		{"id": "gm:c", "direction": "system", "timestamp": "2026-01-15T09:00:00Z"},
		{"id": "gm:d", "direction": "DELETED", "timestamp": "2026-01-15T09:00:00Z"},
		{"id": "", "timestamp": "2026-01-15T09:00:00Z"},
		{"id": "gm:e"},
	} {
		if _, ok := p.message(tc, map[string]any{"id": "conv-a"}, "conv-a"); ok {
			t.Fatalf("expected message to be skipped: %+v", tc)
		}
	}

	ignoredChat := map[string]any{"id": "conv-a", "is_archived": true, "ignored": true}
	if isIgnoredChat(ignoredChat) {
		if _, ok := p.message(map[string]any{"id": "gm:x", "timestamp": "2026-01-15T09:00:00Z"}, ignoredChat, ""); ok {
			t.Fatal("ignored chat message should be skipped")
		}
	}

	chat := map[string]any{
		"id": "conv-b",
		"participants": []any{
			map[string]any{"id": "part-a", "number": testNadiaTel, "identifier_type": "phone", "name": "Nadia Essai"},
		},
	}
	person, fromOwner := p.sender(map[string]any{
		"sender_participant_id":  "part-a",
		"sender_identifier_type": "unknown",
	}, chat, "incoming")
	if fromOwner || person.Phone == "" || person.MessagingID == "" {
		t.Fatalf("unexpected sender fallback: %+v fromOwner=%v", person, fromOwner)
	}

	outPerson, outOwner := p.sender(map[string]any{"sender_name": "Self"}, nil, "outgoing")
	if !outOwner || outPerson.Name != "Self" {
		t.Fatalf("unexpected outgoing sender: %+v fromOwner=%v", outPerson, outOwner)
	}
}

func TestReadStateAndNormalizeMessages(t *testing.T) {
	if got := boolPtr(true); got == nil || !*got {
		t.Fatalf("boolPtr(true) got %v", got)
	}
	if unread, ok := chatUnread(nil); ok || unread {
		t.Fatalf("chatUnread(nil) got %v, %v", unread, ok)
	}
	if unread, ok := chatUnread(map[string]any{"unread": true}); !ok || !unread {
		t.Fatalf("chatUnread(true) got %v, %v", unread, ok)
	}
	if nonEmpty("") != nil || nonEmpty("val") != "val" {
		t.Fatal("nonEmpty helper mismatch")
	}

	if got := messageReadState(map[string]any{}, "2026-01-15T09:00:00Z", true, nil); got == nil || !*got {
		t.Fatalf("owner message should be read: %v", got)
	}
	if got := messageReadState(map[string]any{"status": "INCOMING_DISPLAYED"}, "2026-01-15T09:00:00Z", false, nil); got == nil || !*got {
		t.Fatalf("INCOMING_DISPLAYED should be read: %v", got)
	}
	if got := messageReadState(map[string]any{"status": "INCOMING_RECEIVED"}, "2026-01-15T09:00:00Z", false, nil); got == nil || *got {
		t.Fatalf("INCOMING_RECEIVED should be unread: %v", got)
	}
	if got := messageReadState(map[string]any{"status": "OTHER"}, "2026-01-15T09:00:00Z", false, nil); got != nil {
		t.Fatalf("unknown status should be nil: %v", *got)
	}

	unreadChat := map[string]any{
		"unread":                  true,
		"marked_unread_timestamp": "2026-01-15T10:00:00Z",
		"last_message_id":         "gm:tail",
	}
	if got := messageReadState(map[string]any{"id": "gm:tail", "status": "INCOMING_DISPLAYED"}, "2026-01-15T08:00:00Z", false, unreadChat); got == nil || *got {
		t.Fatalf("last_message_id in unread chat should be unread: %v", got)
	}
	if got := messageReadState(map[string]any{"id": "gm:old", "status": "INCOMING_DISPLAYED"}, "2026-01-15T08:00:00Z", false, unreadChat); got == nil || !*got {
		t.Fatalf("displayed message before marked_unread should be read: %v", got)
	}

	p := phoneReader{}
	items := p.normalizeMessages([]map[string]any{
		{"id": "gm:z", "timestamp": "2026-01-15T10:00:00Z", "text": "late"},
		{"id": "gm:b", "timestamp": "2026-01-15T09:00:00Z", "text": "tie-b"},
		{"id": "gm:skip", "direction": "system", "timestamp": "2026-01-15T08:00:00Z"},
		{"id": "gm:a", "timestamp": "2026-01-15T09:00:00Z", "text": "tie-a"},
	}, map[string]any{"id": "conv-a"}, "conv-a")
	if len(items) != 3 {
		t.Fatalf("expected 3 normalized messages, got %d", len(items))
	}
	if items[0].Ref != "gm:a" || items[1].Ref != "gm:b" || items[2].Ref != "gm:z" {
		t.Fatalf("unexpected sort order: %s, %s, %s", items[0].Ref, items[1].Ref, items[2].Ref)
	}
}
