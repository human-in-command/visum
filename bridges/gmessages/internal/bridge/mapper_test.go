package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func TestCursorRoundTripAndValidation(t *testing.T) {
	if got := EncodeCursor(nil); got != "" {
		t.Fatalf("EncodeCursor(nil) = %q, want empty", got)
	}
	if cur, err := DecodeCursor(""); err != nil || cur != nil {
		t.Fatalf("DecodeCursor empty = (%v, %v), want (nil, nil)", cur, err)
	}

	orig := &gmproto.Cursor{LastItemID: "5002", LastItemTimestamp: 1797282600000}
	enc := EncodeCursor(orig)
	if enc == "" {
		t.Fatal("EncodeCursor returned empty string")
	}
	dec, err := DecodeCursor(enc)
	if err != nil {
		t.Fatalf("DecodeCursor: %v", err)
	}
	if dec.GetLastItemID() != orig.LastItemID || dec.GetLastItemTimestamp() != orig.LastItemTimestamp {
		t.Fatalf("cursor mismatch: got %+v, want %+v", dec, orig)
	}

	for _, bad := range []string{"!!!not-base64!!!", "e30", "eyJpZCI6IjEiLCJ0cyI6LTF9", "eyJpZCI6IjEiLCJ0cyI6MSwiZXh0cmEiOjF9"} {
		if _, err := DecodeCursor(bad); err == nil {
			t.Errorf("DecodeCursor(%q) succeeded, want error", bad)
		}
	}
}

func TestMapConversation(t *testing.T) {
	ts := time.Date(2026, 12, 14, 21, 10, 0, 0, time.UTC).UnixMicro()
	conv := &gmproto.Conversation{
		ConversationID:       "101",
		Name:                 "Nadia Essai",
		LastMessageTimestamp: ts,
		Unread:               true,
		IsGroupChat:          false,
		DefaultOutgoingID:    "1",
		Status:               gmproto.ConversationStatus_ACTIVE,
		ReadOnly:             false,
		LatestMessageID:      "5002",
		Type:                 gmproto.ConversationType_RCS,
		Pinned:               true,
		Participants: []*gmproto.Participant{
			{
				ID: &gmproto.SmallInfo{
					Type:          gmproto.IdentifierType_PHONE,
					Number:        "+33639980102",
					ParticipantID: "1",
				},
				IsMe:       true,
				IsVisible:  true,
				SimPayload: &gmproto.SIMPayload{SIMNumber: 1},
			},
			{
				ID: &gmproto.SmallInfo{
					Type:          gmproto.IdentifierType_PHONE,
					Number:        "+33639980199",
					ParticipantID: "42",
				},
				FirstName:       "Nadia",
				FullName:        "Nadia Essai",
				FormattedNumber: "+33 6 39 98 01 99",
				IsMe:            false,
				IsVisible:       true,
				ContactID:       "c-42",
			},
		},
	}

	chat := MapConversation(conv)
	if chat.ID != "101" || chat.Protocol != "rcs" || chat.Status != "active" || !chat.Unread || !chat.Pinned {
		t.Fatalf("unexpected mapped chat: %+v", chat)
	}
	if chat.LastMessageTimestamp != "2026-12-14T21:10:00Z" || chat.LastMessageID != "5002" {
		t.Fatalf("unexpected last message metadata: %+v", chat)
	}
	if len(chat.Participants) != 2 {
		t.Fatalf("participants count = %d, want 2", len(chat.Participants))
	}
	if !chat.Participants[0].IsMe || chat.Participants[0].SIMNumber != 1 {
		t.Errorf("unexpected self participant: %+v", chat.Participants[0])
	}
	if chat.Participants[1].IdentifierType != "phone" || chat.Participants[1].Number != "+33639980199" {
		t.Errorf("unexpected counterpart participant: %+v", chat.Participants[1])
	}
}

func TestMapMessageSMSMMSRCSAndRedaction(t *testing.T) {
	ts := time.Date(2026, 12, 14, 21, 15, 0, 0, time.UTC).UnixMicro()
	conv := &gmproto.Conversation{
		ConversationID: "101",
		Participants: []*gmproto.Participant{
			{
				ID:        &gmproto.SmallInfo{Type: gmproto.IdentifierType_PHONE, Number: "+33639980199", ParticipantID: "42-alt"},
				IsVisible: false,
			},
			{
				ID:              &gmproto.SmallInfo{Type: gmproto.IdentifierType_PHONE, Number: "+33639980199", ParticipantID: "42"},
				FullName:        "Nadia Essai",
				FormattedNumber: "+33 6 39 98 01 99",
				IsVisible:       true,
			},
		},
	}

	secretKey := []byte("0123456789abcdef0123456789abcdef")
	mms := &gmproto.Message{
		MessageID:      "5010",
		ConversationID: "101",
		ParticipantID:  "42-alt",
		Timestamp:      ts,
		Type:           2, // downloaded MMS
		Subject:        strPtr("Photo subject"),
		MessageStatus:  &gmproto.MessageStatus{Status: gmproto.MessageStatusType_INCOMING_COMPLETE},
		ReplyMessage:   &gmproto.ReplyMessage{MessageID: "5001"},
		LinkPreview:    &gmproto.LinkPreview{URL: "https://example.com/item", Title: "Item", Domain: "example.com"},
		Reactions: []*gmproto.ReactionEntry{{
			Data:           &gmproto.ReactionData{Unicode: "👍", Type: gmproto.EmojiType_LIKE},
			ParticipantIDs: []string{"1"},
		}},
		MessageInfo: []*gmproto.MessageInfo{
			{
				Data: &gmproto.MessageInfo_MessageContent{
					MessageContent: &gmproto.MessageContent{Content: "See attached"},
				},
			},
			{
				ActionMessageID: strPtr("act-1"),
				Data: &gmproto.MessageInfo_MediaContent{
					MediaContent: &gmproto.MediaContent{
						Format:        gmproto.MediaFormats_IMAGE_JPEG,
						MediaID:       "m-img-1",
						MediaName:     "../../secret/photo.jpg",
						Size:          4096,
						Dimensions:    &gmproto.Dimensions{Width: 800, Height: 600},
						DecryptionKey: secretKey,
					},
				},
			},
		},
	}

	got, descs := MapMessage(mms, "101", conv)
	if got.Protocol != "mms" || got.Direction != "incoming" || got.IsFromMe || got.IsTombstone {
		t.Fatalf("unexpected mms classification: %+v", got)
	}
	if got.SenderNumber != "+33639980199" || got.SenderName != "Nadia Essai" {
		t.Errorf("alternate participant resolution failed: %+v", got)
	}
	if got.Subject != "Photo subject" || got.Text != "See attached" || got.ReplyToID != "5001" {
		t.Errorf("unexpected text/subject/reply: %+v", got)
	}
	if len(got.Attachments) != 1 || len(descs) != 1 {
		t.Fatalf("attachments=%d descriptors=%d, want 1/1", len(got.Attachments), len(descs))
	}
	att := got.Attachments[0]
	if att.Filename != "photo.jpg" || att.MimeType != "image/jpeg" || !att.Available || att.IsThumbnailOnly {
		t.Errorf("unexpected attachment DTO: %+v", att)
	}
	if att.DownloadPath != "/chats/101/messages/5010/attachments/act-1" {
		t.Errorf("unexpected download path: %q", att.DownloadPath)
	}
	// Ensure decryption keys never appear in serialized REST output.
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal message: %v", err)
	}
	if strings.Contains(string(encoded), string(secretKey)) || strings.Contains(string(encoded), "m-img-1") {
		t.Errorf("serialized message leaked media key or upstream media ID: %s", string(encoded))
	}

	// Outgoing RCS typed on the phone.
	outgoing := &gmproto.Message{
		MessageID:      "5011",
		ConversationID: "101",
		Timestamp:      ts,
		Type:           4,
		MessageStatus:  &gmproto.MessageStatus{Status: gmproto.MessageStatusType_OUTGOING_DELIVERED},
		MessageInfo: []*gmproto.MessageInfo{{
			Data: &gmproto.MessageInfo_MessageContent{
				MessageContent: &gmproto.MessageContent{Content: "Typed on phone"},
			},
		}},
	}
	outMsg, _ := MapMessage(outgoing, "101", conv)
	if outMsg.Protocol != "rcs" || outMsg.Direction != "outgoing" || !outMsg.IsFromMe {
		t.Errorf("outgoing phone message not flagged is_from_me: %+v", outMsg)
	}

	// System tombstone.
	tomb := &gmproto.Message{
		MessageID:     "5012",
		Timestamp:     ts,
		MessageStatus: &gmproto.MessageStatus{Status: gmproto.MessageStatusType_TOMBSTONE_RCS_GROUP_CREATED},
	}
	tombMsg, _ := MapMessage(tomb, "101", nil)
	if !tombMsg.IsTombstone || tombMsg.Direction != "system" || tombMsg.IsFromMe {
		t.Errorf("tombstone misclassified: %+v", tombMsg)
	}
}

func TestMapSettingsAndSanitizeFilename(t *testing.T) {
	settings := &gmproto.Settings{
		SIMCards: []*gmproto.SIMCard{
			{
				SIMParticipant: &gmproto.SIMParticipant{ID: "2"},
				RCSChats:       &gmproto.RCSChats{Enabled: false},
				SIMData: &gmproto.SIMData{
					Bool1:                    false,
					InternationalPhoneNumber: "+33639980103",
					SIMPayload:               &gmproto.SIMPayload{SIMNumber: 2},
				},
			},
			{
				SIMParticipant: &gmproto.SIMParticipant{ID: "1"},
				RCSChats:       &gmproto.RCSChats{Enabled: true},
				SIMData: &gmproto.SIMData{
					Bool1:                    true,
					InternationalPhoneNumber: "+33639980102",
					SIMPayload:               &gmproto.SIMPayload{SIMNumber: 1},
				},
			},
		},
		RCSSettings: &gmproto.RCSSettings{IsDefaultSMSApp: boolPtr(true)},
	}
	sims, defSMS := MapSettings(settings)
	if len(sims) != 2 || sims[0].ParticipantID != "1" || !sims[0].RCSEnabled || !sims[0].IsDefault {
		t.Fatalf("unexpected SIM mapping: %+v", sims)
	}
	if defSMS == nil || !*defSMS {
		t.Fatalf("expected isDefaultSMSApp=true, got %v", defSMS)
	}

	if got := SanitizeFilename("../../.hidden\x00name.pdf"); got != "hiddenname.pdf" {
		t.Errorf("SanitizeFilename NUL = %q, want hiddenname.pdf", got)
	}
	if got := SanitizeFilename("report\nfinal.pdf"); got != "report_final.pdf" {
		t.Errorf("SanitizeFilename control = %q, want report_final.pdf", got)
	}
	for _, bad := range []string{"..", "/", "\\", ". ..", "///", "..."} {
		if got := SanitizeFilename(bad); got != "attachment" {
			t.Errorf("SanitizeFilename(%q) = %q, want attachment", bad, got)
		}
	}
	if got := safePartID("a::b:c/d", "5010", 0); got != "a__b_c_d" || strings.Contains(got, ":") || strings.Contains(got, "/") {
		t.Errorf("safePartID = %q, must not contain ':' or '/'", got)
	}
}
