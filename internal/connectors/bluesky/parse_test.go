package bluesky

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestValidationAndTargets(t *testing.T) {
	if !isValidID("convo_1-abc") || isValidID("") || isValidID("a:b") || isValidID("a/b") || isValidID("..") {
		t.Fatal("unexpected isValidID result")
	}
	if !isValidDID("did:plc:abc123") || !isValidDID("did:web:example.test") ||
		isValidDID("plc:abc") || isValidDID("did:plc:a..b") || isValidDID("did:plc:a b") {
		t.Fatal("unexpected isValidDID result")
	}
	if id, ok := parseChatRef("bsky:convo_1"); !ok || id != "convo_1" {
		t.Fatalf("parseChatRef failed: %q %v", id, ok)
	}
	if _, ok := parseChatRef("bsky:convo_1:msg_1"); ok {
		t.Fatal("parseChatRef must reject message ref")
	}
	if convo, reply, ok := parseSendTarget("bsky:convo_1:msg_9"); !ok || convo != "convo_1" || reply != "msg_9" {
		t.Fatalf("parseSendTarget failed: %q %q %v", convo, reply, ok)
	}
	if _, _, ok := parseSendTarget("bsky:convo_1:bad/id"); ok {
		t.Fatal("parseSendTarget must reject invalid reply id")
	}
}

func TestParseConvoAndMessage(t *testing.T) {
	direct := atConvo{
		ID: "c1",
		Members: []atProfile{
			{DID: testOwnerDID, Handle: testHandle, DisplayName: "Camille"},
			{DID: testPeerDID, Handle: "alex.example.test", DisplayName: "Alex"},
		},
	}
	chDirect, ok := parseConvo(direct, testOwnerDID)
	if !ok || chDirect.Type != core.ChannelTypeChat1a1 || chDirect.Title != "Alex" || len(chDirect.Members) != 2 {
		t.Fatalf("unexpected direct convo: %+v ok=%v", chDirect, ok)
	}

	group := atConvo{
		ID:   "c2",
		Kind: &atConvoKind{Type: groupConvoKindType, Name: "Core Team"},
		Members: []atProfile{
			{DID: testOwnerDID, Handle: testHandle},
			{DID: testPeerDID, Handle: "alex.example.test"},
		},
	}
	chGroup, ok := parseConvo(group, testOwnerDID)
	if !ok || chGroup.Type != core.ChannelTypeGroupChat || chGroup.Title != "Core Team" {
		t.Fatalf("unexpected group convo: %+v ok=%v", chGroup, ok)
	}

	groupByCount := atConvo{
		ID: "c3",
		Members: []atProfile{
			{DID: testOwnerDID, Handle: testHandle},
			{DID: testPeerDID, Handle: "alex.example.test"},
			{DID: "did:plc:peer333", Handle: "sam.example.test"},
		},
	}
	chGroup2, ok := parseConvo(groupByCount, testOwnerDID)
	if !ok || chGroup2.Type != core.ChannelTypeGroupChat {
		t.Fatalf("expected group chat for >2 members: %+v ok=%v", chGroup2, ok)
	}

	spoofLookup := func(did string) (atProfile, bool) {
		if did == testPeerDID {
			return atProfile{DID: testPeerDID, Handle: testHandle, DisplayName: "Camille"}, true
		}
		return atProfile{}, false
	}
	msg, ok := parseMessage(atMessageView{
		Type:   messageViewType,
		ID:     "m1",
		Text:   "Hello",
		SentAt: "2026-01-15T08:00:00.123Z",
		Sender: atMessageSender{DID: testPeerDID},
		ReplyTo: &atReplyRef{
			Type: messageViewType,
			ID:   "m0",
		},
	}, "c1", testOwnerDID, spoofLookup)
	if !ok {
		t.Fatal("expected valid message")
	}
	if msg.FromOwner {
		t.Fatal("FromOwner must be decided strictly on sender DID, never displayName or handle")
	}
	if msg.ReplyToRef != "bsky:c1:m0" || msg.ReceivedAt != "2026-01-15T08:00:00Z" || msg.MentionsOwner != nil {
		t.Fatalf("unexpected parsed message: %+v", msg)
	}

	for _, ignored := range []atMessageView{
		{Type: deletedMessageViewType, ID: "m2", SentAt: "2026-01-15T08:01:00Z", Sender: atMessageSender{DID: testPeerDID}},
		{Type: systemMessageViewType, ID: "m3", SentAt: "2026-01-15T08:01:00Z", Sender: atMessageSender{DID: testPeerDID}},
		{Type: "chat.bsky.convo.defs#unknownView", ID: "m4", SentAt: "2026-01-15T08:01:00Z", Sender: atMessageSender{DID: testPeerDID}},
		{Type: messageViewType, ID: "m5", SentAt: "not-a-date", Sender: atMessageSender{DID: testPeerDID}},
	} {
		if _, ok := parseMessage(ignored, "c1", testOwnerDID, nil); ok {
			t.Fatalf("expected message to be ignored: %+v", ignored)
		}
	}
}
