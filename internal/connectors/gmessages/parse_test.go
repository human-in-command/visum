package gmessages

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestInstantISO(t *testing.T) {
	cases := []struct {
		name            string
		value, fallback any
		want            string
	}{
		{"rfc3339", "2026-01-15T09:00:00Z", nil, "2026-01-15T09:00:00Z"},
		{"offset", "2026-01-15T10:00:00+01:00", nil, "2026-01-15T09:00:00Z"},
		{"seconds", json.Number("1768467600"), nil, "2026-01-15T09:00:00Z"},
		{"milliseconds", json.Number("1768467600000"), nil, "2026-01-15T09:00:00Z"},
		{"microseconds", json.Number("1768467600000000"), nil, "2026-01-15T09:00:00Z"},
		{"digits text", "1768467600000", nil, "2026-01-15T09:00:00Z"},
		{"fallback", "", json.Number("1768467600000000"), "2026-01-15T09:00:00Z"},
		{"unreadable", "yesterday", nil, ""},
		{"nothing", nil, nil, ""},
		{"bool", true, nil, ""},
	}
	for _, tc := range cases {
		if got := instantISO(tc.value, tc.fallback); got != tc.want {
			t.Fatalf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPhonesComeFromNumberFieldsOnly(t *testing.T) {
	p := phoneReader{defaultCountryCode: "33"}
	cases := []struct {
		name                string
		number, kind, other string
		want                string
	}{
		{"e164", "+33639980002", "phone", "", "+33639980002"},
		{"national with default code", "06 39 98 00 02", "", "", "+33639980002"},
		{"formatted fallback", "", "", "+33 6 39 98 00 02", "+33639980002"},
		{"short code", "36105", "", "", ""},
		{"alphanumeric sender", "SNCF", "", "", ""},
		{"email", "someone@example.test", "", "", ""},
		{"bot suffix", "service.goog", "", "", ""},
		{"unknown marker", unknownSenderMarker, "", "", ""},
		{"bot type", "+33639980002", "penpal_bot", "", ""},
		{"short type", "+33639980002", "phone_short_no_country", "", "+33639980002"},
		{"french toll free", "+33812345678", "phone", "", "+33812345678"},
		{"french short", "+3361234", "phone", "", ""},
		{"nanp toll free", "+18005550100", "phone", "", "+18005550100"},
		{"nanp number", "+14155550100", "phone", "", "+14155550100"},
		{"bidi marks", "\u202a+33639980002\u202c", "", "", "+33639980002"},
	}
	for _, tc := range cases {
		if got := p.participantPhone(tc.number, tc.other, tc.kind); got != tc.want {
			t.Fatalf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	if (phoneReader{}).participantPhone("06 39 98 00 02", "", "") != "" {
		t.Fatal("without a default country code a national number is no identity")
	}
}

func TestMessageParsing(t *testing.T) {
	p := phoneReader{}
	chat := map[string]any{
		"id": "c1", "name": "Nadia Essai",
		"participants": []any{
			map[string]any{"id": "p-me", "number": testOwnerTel, "identifier_type": "phone", "is_me": true},
			map[string]any{"id": "p-n", "number": testNadiaTel, "identifier_type": "phone", "name": "Nadia Essai"},
		},
	}
	base := func() map[string]any {
		return map[string]any{"id": "gm:m1", "timestamp": "2026-01-15T09:00:00Z", "text": "Hi", "reply_to_id": "gm:m0"}
	}
	msg, ok := p.message(base(), chat, "c1")
	if !ok || msg.Ref != "gm:m1" || msg.ReplyToRef != "gm:m0" || msg.ChannelRef != "gm:c1" || msg.ConversationRef != "gm:c1" {
		t.Fatalf("references: %+v", msg)
	}

	// The owner is told by the identity of the participant, never by a name.
	raw := base()
	raw["sender_participant_id"], raw["sender_name"] = "p-me", "Nadia Essai"
	if owned, _ := p.message(raw, chat, "c1"); !owned.FromOwner {
		t.Fatalf("a sender that is an is_me participant writes as the owner: %+v", owned)
	}
	raw = base()
	raw["sender_name"] = testOwnerTel // a name that looks like the owner number is only a label
	if other, _ := p.message(raw, chat, "c1"); other.FromOwner || other.Author.Phone != "" {
		t.Fatalf("a display name is no identity: %+v", other)
	}
	raw = base()
	raw["sender_participant_id"] = "p-n"
	if known, _ := p.message(raw, chat, "c1"); known.Author.Phone != testNadiaTel || known.Author.Name != "Nadia Essai" {
		t.Fatalf("the number of the participant completes the sender: %+v", known.Author)
	}

	for name, mutate := range map[string]func(map[string]any){
		"tombstone": func(m map[string]any) { m["is_tombstone"] = true },
		"deleted":   func(m map[string]any) { m["is_deleted"] = true },
		"system":    func(m map[string]any) { m["direction"] = "system" },
		"no date":   func(m map[string]any) { delete(m, "timestamp") },
		"no id":     func(m map[string]any) { m["id"] = "" },
	} {
		raw := base()
		mutate(raw)
		if _, ok := p.message(raw, chat, "c1"); ok {
			t.Fatalf("%s must be skipped", name)
		}
	}
	if _, ok := p.message(base(), map[string]any{"id": "c1", "status": "spam"}, "c1"); ok {
		t.Fatal("a message of a spam chat is skipped")
	}

	long := base()
	long["text"] = strings.Repeat("é", core.SourceBodyMaxRunes+10)
	if cut, _ := p.message(long, chat, "c1"); len([]rune(cut.Body)) != core.SourceBodyMaxRunes {
		t.Fatalf("the body is cut in runes: %d", len([]rune(cut.Body)))
	}
}

// visum#355 / #669: no sender is dropped by its number shape or identifier type. A short code, an
// alphanumeric sender and a toll-free number all keep a contact identity: an E.164 phone when the
// number is one, else the cleaned identifier itself as the messaging id.
func TestEverySenderKeepsAnIdentity(t *testing.T) {
	p := phoneReader{defaultCountryCode: "33"}
	cases := []struct {
		name, number, kind string
		wantPhone, wantID  string
	}{
		{"short code", "36105", "phone_short_no_country", "", "gm:36105"},
		{"alphanumeric sender", "SNCF", "alpha_short_no_country", "", "gm:SNCF"},
		{"toll free", "+18005550100", "phone", "+18005550100", "gm:+18005550100"},
		{"french toll free", "+33812345678", "phone", "+33812345678", "gm:+33812345678"},
	}
	for _, tc := range cases {
		raw := map[string]any{
			"id": "gm:m-" + tc.name, "timestamp": "2026-01-15T09:00:00Z", "text": "code",
			"sender_number": tc.number, "sender_identifier_type": tc.kind,
		}
		msg, ok := p.message(raw, nil, "c1")
		if !ok {
			t.Fatalf("%s: message skipped", tc.name)
		}
		if msg.Author.Phone != tc.wantPhone || msg.Author.MessagingID != tc.wantID || msg.Author.Name == "" {
			t.Fatalf("%s: author = %+v, want phone %q and messaging id %q with a name", tc.name, msg.Author, tc.wantPhone, tc.wantID)
		}
	}
}

func TestAutomatedChatsGiveNoPhoneIdentity(t *testing.T) {
	p := phoneReader{}
	chat := map[string]any{"id": "bot", "read_only": true, "participants": []any{
		map[string]any{"id": "p-b", "number": testNadiaTel, "identifier_type": "phone", "name": "Service"},
	}}
	msg, ok := p.message(map[string]any{
		"id": "m", "timestamp": "2026-01-15T09:00:00Z", "sender_participant_id": "p-b", "sender_number": testNadiaTel,
		"sender_identifier_type": "phone", "text": "code",
	}, chat, "bot")
	if !ok || msg.Author.Phone != "" || msg.Author.MessagingID != "" {
		t.Fatalf("a one-way service has no phone identity: %+v", msg.Author)
	}
}

func TestAttachmentDescriptors(t *testing.T) {
	files := attachmentFiles(map[string]any{"attachments": []any{
		map[string]any{"id": "p:1", "filename": "../../evil.sh", "mime_type": "", "size": json.Number("12")},
		map[string]any{"id": "p2", "filename": "", "mime_type": "image/png"},
		map[string]any{"id": "", "filename": "ignored"},
		map[string]any{"id": "p3", "filename": "voice.ogg", "size": json.Number("-4")},
	}}, "c", "m")
	if len(files) != 3 {
		t.Fatalf("a part without an id is skipped: %+v", files)
	}
	if files[0].ID != "c::m::p:1" || files[0].Name != "evil.sh" || files[0].Size != 12 {
		t.Fatalf("first file: %+v", files[0])
	}
	if files[1].Name != "attachment-p2" || files[1].Type != "image/png" || files[2].Size != 0 {
		t.Fatalf("other files: %+v", files[1:])
	}
}

func TestChannelTitleAndMembers(t *testing.T) {
	p := phoneReader{}
	raw := map[string]any{"id": "g1", "is_group": true, "participants": []any{
		map[string]any{"id": "p-me", "number": testOwnerTel, "identifier_type": "phone", "is_me": true},
		map[string]any{"id": "p1", "number": testNadiaTel, "identifier_type": "phone", "name": "Nadia Essai"},
		map[string]any{"id": "p2", "number": testClaireTel, "identifier_type": "phone", "name": "Claire Essai"},
		map[string]any{"id": "p3", "number": "+33639980004", "identifier_type": "phone", "is_visible": false},
	}}
	channel, ok := p.channel(raw, nil)
	if !ok || channel.Type != core.ChannelTypeGroupChat || channel.Title != "Nadia Essai, Claire Essai, +33639980004" {
		t.Fatalf("a group without a name is titled by its first counterparts: %+v", channel)
	}
	phones := make([]string, 0, len(channel.Members))
	for _, member := range channel.Members {
		phones = append(phones, member.Phone)
	}
	if !slices.Equal(phones, []string{testOwnerTel, testNadiaTel, testClaireTel}) {
		t.Fatalf("a hidden participant is no member: %v", phones)
	}
	if _, ok := p.channel(map[string]any{"id": "x", "status": "blocked"}, nil); ok {
		t.Fatal("a blocked chat is no channel")
	}
}

func TestMessageReadStateAndChannelUnread(t *testing.T) {
	p := phoneReader{}
	rawMsg := func(id, at, status string, mine bool) map[string]any {
		return map[string]any{
			"id": id, "timestamp": at, "status": status, "is_from_me": mine, "text": "x",
		}
	}
	assertRead := func(name string, got *bool, want *bool) {
		t.Helper()
		if want == nil {
			if got != nil {
				t.Fatalf("%s: expected nil Read, got %v", name, *got)
			}
			return
		}
		if got == nil || *got != *want {
			t.Fatalf("%s: expected Read=%v, got %v", name, *want, got)
		}
	}

	// Outgoing messages and read conversations are always marked read.
	unreadChat := map[string]any{
		"id": "c1", "unread": true, "marked_unread_timestamp": "2026-01-15T09:05:00Z", "last_message_id": "m3",
	}
	readChat := map[string]any{"id": "c1", "unread": false}
	if m, ok := p.message(rawMsg("m0", "2026-01-15T09:00:00Z", "", true), unreadChat, "c1"); !ok {
		t.Fatal("outgoing message skipped")
	} else {
		assertRead("outgoing", m.Read, boolPtr(true))
	}
	if m, ok := p.message(rawMsg("m0", "2026-01-15T09:00:00Z", "INCOMING_COMPLETE", false), readChat, "c1"); !ok {
		t.Fatal("read chat message skipped")
	} else {
		assertRead("read chat", m.Read, boolPtr(true))
	}

	// Unread chat: marked_unread_timestamp and last_message_id force unread; older ones follow INCOMING_DISPLAYED.
	for _, tc := range []struct {
		name, id, at, status string
		want                 bool
	}{
		{"older displayed", "m1", "2026-01-15T09:00:00Z", "INCOMING_DISPLAYED", true},
		{"older complete", "m2", "2026-01-15T09:02:00Z", "INCOMING_COMPLETE", false},
		{"last message marked", "m3", "2026-01-15T09:04:00Z", "INCOMING_DISPLAYED", false},
		{"at mark", "m4", "2026-01-15T09:05:00Z", "INCOMING_DISPLAYED", false},
	} {
		m, ok := p.message(rawMsg(tc.id, tc.at, tc.status, false), unreadChat, "c1")
		if !ok {
			t.Fatalf("%s skipped", tc.name)
		}
		assertRead(tc.name, m.Read, boolPtr(tc.want))
	}

	// Without chat unread context, INCOMING_DISPLAYED is read, other INCOMING_* unread, and unknown status is nil.
	for _, tc := range []struct {
		name, status string
		want         *bool
	}{
		{"displayed", "INCOMING_DISPLAYED", boolPtr(true)},
		{"incoming", "INCOMING_COMPLETE", boolPtr(false)},
		{"unknown", "", nil},
	} {
		m, ok := p.message(rawMsg("m", "2026-01-15T09:00:00Z", tc.status, false), map[string]any{"id": "c1"}, "c1")
		if !ok {
			t.Fatalf("%s skipped", tc.name)
		}
		assertRead("no unread "+tc.name, m.Read, tc.want)
	}

	// Channel Unread mirrors the bridge boolean and stays nil when omitted or null.
	chTrue, _ := p.channel(map[string]any{"id": "c1", "unread": true}, nil)
	chFalse, _ := p.channel(map[string]any{"id": "c1", "unread": false}, nil)
	chAbsent, _ := p.channel(map[string]any{"id": "c1"}, nil)
	chNull, _ := p.channel(map[string]any{"id": "c1", "unread": nil}, nil)
	assertRead("channel unread true", chTrue.Unread, boolPtr(true))
	assertRead("channel unread false", chFalse.Unread, boolPtr(false))
	assertRead("channel unread absent", chAbsent.Unread, nil)
	assertRead("channel unread null", chNull.Unread, nil)
}
