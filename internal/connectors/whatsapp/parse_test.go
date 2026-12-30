package whatsapp

import (
	"encoding/json"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestParseInstantISOAndUnix(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   any
		want string
	}{
		{"nil", nil, ""},
		{"bool", true, ""},
		{"empty string", "   ", ""},
		{"iso utc", "2024-01-02T03:04:05Z", "2024-01-02T03:04:05Z"},
		{"unix int", int(1700000000), "2023-11-14T22:13:20Z"},
		{"unix int64", int64(1700000000), "2023-11-14T22:13:20Z"},
		{"unix float millis", float64(1700000000000), "2023-11-14T22:13:20Z"},
		{"json number", json.Number("1700000000"), "2023-11-14T22:13:20Z"},
		{"digit string", "1700000000", "2023-11-14T22:13:20Z"},
		{"invalid string", "not-a-date", ""},
		{"unsupported type", []string{"x"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseInstantISO(tc.in); got != tc.want {
				t.Fatalf("parseInstantISO(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
	if got := unixInstantISO(1e20); got != "" {
		t.Errorf("overflow unixInstantISO = %q, want empty", got)
	}
}

func TestExtractResultsObjectsAndPagination(t *testing.T) {
	for _, body := range []string{"{bad", "", `{}`, `{"error":"offline"}`, `{"results":{}}`, `{"results":{"status":"ok"}}`,
		`{"results":"offline"}`, `{"data":"offline"}`, `"offline"`} {
		if rows, pag, ok := extractResults([]byte(body)); ok || rows != nil || pag != nil {
			t.Errorf("%q = %v %v %t, want unreadable", body, rows, pag, ok)
		}
	}
	for _, body := range []string{`[]`, `null`, `{"results":[]}`, `{"results":null}`, `{"results":{"data":[]}}`,
		`{"results":{"data":null}}`, `{"data":[]}`, `{"data":null}`} {
		if rows, _, ok := extractResults([]byte(body)); !ok || len(rows) != 0 {
			t.Errorf("%q = %v %t, want an empty list", body, rows, ok)
		}
	}
	rows, pag, _ := extractResults([]byte(`[{"id":"a"}]`))
	if len(rows) != 1 || pag != nil {
		t.Fatalf("list = %v %v", rows, pag)
	}
	rows, pag, _ = extractResults([]byte(`{"results":{"data":[{"id":"b"}],"pagination":{"total":10,"limit":5,"offset":2}}}`))
	if len(rows) != 1 || pag == nil || pag.Total == nil || *pag.Total != 10 || *pag.Limit != 5 || *pag.Offset != 2 {
		t.Fatalf("nested = %v %+v", rows, pag)
	}
	rows, pag, _ = extractResults([]byte(`{"results":[{"id":"c"}]}`))
	if len(rows) != 1 || pag != nil {
		t.Fatalf("results array = %v %v", rows, pag)
	}
	rows, pag, _ = extractResults([]byte(`{"data":[{"id":"d"}],"pagination":{"total":3}}`))
	if len(rows) != 1 || pag == nil || pag.Total == nil || *pag.Total != 3 {
		t.Fatalf("top data = %v %+v", rows, pag)
	}

	if obj, ok := resultsObject([]byte(`{"results":{"k":"v"}}`)); !ok || obj["k"] != "v" {
		t.Fatalf("resultsObject results = %v %v", obj, ok)
	}
	if obj, ok := resultsObject([]byte(`{"message_id":"id-a"}`)); !ok || obj["message_id"] != "id-a" {
		t.Fatalf("resultsObject message_id = %v %v", obj, ok)
	}
	if obj, ok := resultsObject([]byte(`{"pair_code":"1234"}`)); !ok || obj["pair_code"] != "1234" {
		t.Fatalf("resultsObject pair_code = %v %v", obj, ok)
	}
	if _, ok := resultsObject([]byte(`{"other":1}`)); ok {
		t.Fatalf("expected false for unrecognized object")
	}
}

func TestMimeTypeAndSafeServerPath(t *testing.T) {
	if got := mimeType("image", ""); got != "image/jpeg" {
		t.Errorf("mimeType image = %q", got)
	}
	if got := mimeType("", "voice.opus"); got != "audio/opus" && got != "audio/ogg" {
		t.Errorf("mimeType opus = %q", got)
	}
	if got := mimeType("unknown", "noext"); got != "application/octet-stream" {
		t.Errorf("mimeType fallback = %q", got)
	}

	got, err := safeServerPath("media/sub/photo.jpg")
	if err != nil || got != "media/sub/photo.jpg" {
		t.Fatalf("safe valid = %q %v", got, err)
	}
	for _, bad := range []string{"", "a\x00b", "/etc/passwd", "C:\\temp\\x", "../secret", "a/../../b", "."} {
		if _, err := safeServerPath(bad); err == nil {
			t.Errorf("expected unsafe error for %q", bad)
		}
	}
}

func TestMembersFromJIDParticipantAndMessages(t *testing.T) {
	p := memberFromJID("33612345678@s.whatsapp.net", "Alice", "")
	if p.Name != "Alice" || p.Phone == "" || p.MessagingID != RefPrefix+":33612345678@s.whatsapp.net" {
		t.Fatalf("memberFromJID = %+v", p)
	}
	fromLid := memberFromParticipant(map[string]any{"lid": "12345@lid", "phone_number": "+33600000001"})
	if fromLid.Phone == "" || fromLid.Name != "12345" {
		t.Fatalf("memberFromParticipant = %+v", fromLid)
	}
	if empty := memberFromParticipant(nil); empty != (core.SourcePerson{}) {
		t.Fatalf("nil participant = %+v", empty)
	}
	deduped := membersFromMessages([]core.SourceMessage{
		{Author: p},
		{Author: p},
		{Author: fromLid},
	})
	if len(deduped) != 2 {
		t.Fatalf("membersFromMessages len = %d (%+v), want 2", len(deduped), deduped)
	}
}

func TestParseAttachmentReplyMessageAndChannel(t *testing.T) {
	if _, ok := parseAttachment(map[string]any{}, "c@s.whatsapp.net", "id-1"); ok {
		t.Fatal("expected empty attachment to return false")
	}
	att, ok := parseAttachment(map[string]any{
		"media_type":  "image",
		"file_length": 42,
	}, "c@s.whatsapp.net", "id-1")
	if !ok || att.Type != "image/jpeg" || att.Size != 42 || att.Name != "image-id-1" {
		t.Fatalf("attachment = %+v %v", att, ok)
	}
	named, ok := parseAttachment(map[string]any{
		"media": map[string]any{"filename": "doc.pdf", "size": 99},
	}, "c@s.whatsapp.net", "id-2")
	if !ok || named.Name != "doc.pdf" || named.Type != "application/pdf" || named.Size != 99 {
		t.Fatalf("named attachment = %+v %v", named, ok)
	}

	if got := parseReplyTo(map[string]any{"quoted_message_id": RefPrefix + ":q1"}); got != RefPrefix+":q1" {
		t.Errorf("direct reply = %q", got)
	}
	if got := parseReplyTo(map[string]any{"context_metadata": `{"reply_to_id":"q2"}`}); got != RefPrefix+":q2" {
		t.Errorf("metadata string reply = %q", got)
	}
	if got := parseReplyTo(map[string]any{"context_metadata": map[string]any{"replied_to_id": "q3"}}); got != RefPrefix+":q3" {
		t.Errorf("metadata map reply = %q", got)
	}

	if _, ok := parseMessage(nil, ""); ok {
		t.Fatal("nil message should return false")
	}
	if _, ok := parseMessage(map[string]any{"id": "x", "media_type": "call", "timestamp": 1700000000}, "123@s.whatsapp.net"); ok {
		t.Fatal("call message should be skipped")
	}
	if _, ok := parseMessage(map[string]any{"id": "x", "sender_jid": "status@broadcast", "timestamp": 1700000000}, "123@s.whatsapp.net"); ok {
		t.Fatal("status broadcast should be skipped")
	}
	if _, ok := parseMessage(map[string]any{"id": "x"}, "123@s.whatsapp.net"); ok {
		t.Fatal("missing timestamp should be skipped")
	}

	parsed, ok := parseMessage(map[string]any{
		"id":         "alpha-1",
		"sender_jid": "33611112222@s.whatsapp.net",
		"timestamp":  1700000000,
		"text":       "Hello",
		"is_from_me": false,
		"media_type": "image",
	}, "33611112222@s.whatsapp.net")
	if !ok || parsed.Body != "Hello" || !parsed.HasAttachments || parsed.ReplyToRef != "" {
		t.Fatalf("parsed = %+v %v", parsed, ok)
	}

	ch, ok := parseChannel(map[string]any{"jid": "33611112222@s.whatsapp.net"}, []core.SourceMessage{parsed})
	if !ok || ch.Type != core.ChannelTypeChat1a1 || ch.Title != "33611112222" || len(ch.Members) != 1 {
		t.Fatalf("1a1 channel = %+v %v", ch, ok)
	}
	grp, ok := parseChannel(map[string]any{"jid": "120363000@g.us", "name": "Team"}, []core.SourceMessage{parsed})
	if !ok || grp.Type != core.ChannelTypeGroupChat || grp.Title != "Team" {
		t.Fatalf("group channel = %+v %v", grp, ok)
	}
	if _, ok := parseChannel(nil, nil); ok {
		t.Fatal("nil channel should return false")
	}
}
