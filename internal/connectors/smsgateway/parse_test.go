package smsgateway

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestInstantISO(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
	}{
		{"rfc3339", "2026-12-10T08:30:00Z", "2026-12-10T08:30:00Z"},
		{"offset", "2026-12-10T09:30:00+01:00", "2026-12-10T08:30:00Z"},
		{"seconds", json.Number("1765355400"), "2025-12-10T08:30:00Z"},
		{"milliseconds", json.Number("1765355400000"), "2025-12-10T08:30:00Z"},
		{"text seconds", "1765355400", "2025-12-10T08:30:00Z"},
		{"unreadable", "yesterday", ""},
		{"empty", "", ""},
		{"bool", true, ""},
		{"nil", nil, ""},
	}
	for _, tc := range cases {
		if got := instantISO(tc.in); got != tc.want {
			t.Fatalf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseInboxItems(t *testing.T) {
	for _, okBody := range []string{
		`[{"id":"1"}]`,
		`{"messages":[{"id":"1"}]}`,
		`{"items":[{"id":"1"}]}`,
		`{"results":[{"id":"1"}]}`,
	} {
		items, n, ok := parseInboxItems([]byte(okBody))
		if !ok || n != 1 || len(items) != 1 {
			t.Fatalf("expected readable list for %s, got ok=%v n=%d items=%v", okBody, ok, n, items)
		}
	}
	for _, badBody := range []string{
		``,
		`<html>login</html>`,
		`{"messages":`,
		`{"ok":true}`,
		`{"messages":"x"}`,
		`{"messages":null}`,
		`[] trailing`,
	} {
		if _, _, ok := parseInboxItems([]byte(badBody)); ok {
			t.Fatalf("expected unreadable list for %q", badBody)
		}
	}
}

func TestParseMessageAndChannel(t *testing.T) {
	rawPhone := map[string]any{
		"id":             "sms-1",
		"sender":         "+33 6 39 98 02 03",
		"contentPreview": "Hello",
		"createdAt":      "2026-12-10T09:30:00+01:00",
		"attachments": []any{
			map[string]any{"partId": json.Number("7"), "name": "../../photo.jpg", "contentType": "image/jpeg", "size": json.Number("12")},
			map[string]any{"partId": "", "name": "skip"},
		},
	}
	msg, ok := parseMessage(rawPhone, "")
	if !ok || msg.Ref != "sms:sms-1" || msg.ChannelRef != "sms:+33639980203" || msg.FromOwner {
		t.Fatalf("unexpected parsed message: %+v ok=%v", msg, ok)
	}
	if msg.Author.Phone != "+33639980203" || msg.Author.MessagingID != "sms:+33639980203" {
		t.Fatalf("unexpected author: %+v", msg.Author)
	}
	if msg.Read != nil {
		t.Fatalf("sms_gateway never invents a message read state: %v", *msg.Read)
	}
	if !msg.HasAttachments || len(msg.Attachments) != 1 || msg.Attachments[0].ID != "sms-1::7" || msg.Attachments[0].Name != "photo.jpg" {
		t.Fatalf("unexpected attachments: %+v", msg.Attachments)
	}
	ch := channelFromMessage(msg)
	if ch.Type != core.ChannelTypeChat1a1 || ch.Unread != nil || len(ch.Members) != 1 || ch.Members[0].Phone != "+33639980203" {
		t.Fatalf("unexpected channel: %+v", ch)
	}

	// Alphanumeric / short-code sender keeps message without inventing a phone identity or member.
	rawAlpha := map[string]any{
		"id":             "sms-2",
		"sender":         "INFO-EXAMPLE",
		"contentPreview": strings.Repeat("é", core.SourceBodyMaxRunes+5),
		"createdAt":      "2026-12-10T10:00:00Z",
	}
	alpha, ok := parseMessage(rawAlpha, "")
	if !ok || alpha.Author.Phone != "" || alpha.Author.MessagingID != "" || len([]rune(alpha.Body)) != core.SourceBodyMaxRunes {
		t.Fatalf("unexpected alpha message: %+v ok=%v", alpha, ok)
	}
	if alphaCh := channelFromMessage(alpha); alphaCh.Ref != "sms:INFO-EXAMPLE" || len(alphaCh.Members) != 0 {
		t.Fatalf("unexpected alpha channel: %+v", alphaCh)
	}

	// National number normalizes only when default_country_code is set.
	nat, _ := parseMessage(map[string]any{"id": "n1", "sender": "06 39 98 02 03", "createdAt": "2026-12-10T10:00:00Z"}, "")
	natWithCode, _ := parseMessage(map[string]any{"id": "n1", "sender": "06 39 98 02 03", "createdAt": "2026-12-10T10:00:00Z"}, "33")
	if nat.Author.Phone != "" || natWithCode.Author.Phone != "+33639980203" {
		t.Fatalf("default_country_code mismatch: without=%q with=%q", nat.Author.Phone, natWithCode.Author.Phone)
	}

	// Missing id or unreadable date is skipped.
	for _, bad := range []map[string]any{
		nil,
		{"id": "", "createdAt": "2026-12-10T10:00:00Z"},
		{"id": "x", "createdAt": "not-a-date"},
	} {
		if _, ok := parseMessage(bad, ""); ok {
			t.Fatalf("expected %+v to be skipped", bad)
		}
	}

	// Normalized messages are sorted oldest-first by ReceivedAt, then Ref.
	sorted := normalizeMessages([]map[string]any{
		{"id": "b", "sender": testNadiaTel, "createdAt": "2026-12-10T10:00:00Z"},
		{"id": "a", "sender": testNadiaTel, "createdAt": "2026-12-10T10:00:00Z"},
		{"id": "early", "sender": testNadiaTel, "createdAt": "2026-12-10T09:00:00Z"},
	}, "")
	gotRefs := []string{sorted[0].Ref, sorted[1].Ref, sorted[2].Ref}
	if !slices.Equal(gotRefs, []string{"sms:early", "sms:a", "sms:b"}) {
		t.Fatalf("unexpected sort order: %v", gotRefs)
	}
}
