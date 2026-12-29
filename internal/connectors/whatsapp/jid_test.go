package whatsapp

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestNormalizeJIDAndParts(t *testing.T) {
	if got := normalizeJID("  " + RefPrefix + ":12345:2@S.WHATSAPP.NET  "); got != "12345@s.whatsapp.net" {
		t.Fatalf("normalizeJID device+case: got %q", got)
	}
	if got := normalizeJID(" 12345:3 "); got != "12345" {
		t.Fatalf("normalizeJID no domain: got %q", got)
	}
	if got := normalizeJID("@s.whatsapp.net"); got != "" {
		t.Fatalf("normalizeJID empty local: got %q", got)
	}
	if got := normalizeJID("12345@"); got != "" {
		t.Fatalf("normalizeJID empty domain: got %q", got)
	}
	if got := jidDomain("12345@g.us"); got != "g.us" {
		t.Fatalf("jidDomain: got %q", got)
	}
	if got := jidDomain("plain"); got != "" {
		t.Fatalf("jidDomain plain: got %q", got)
	}
	if got := jidLocal("12345@g.us"); got != "12345" {
		t.Fatalf("jidLocal: got %q", got)
	}
	if got := jidLocal("plain"); got != "plain" {
		t.Fatalf("jidLocal plain: got %q", got)
	}
}

func TestJIDValidationAndKinds(t *testing.T) {
	if !isIgnoredJID("status@broadcast") || !isIgnoredJID("abc@newsletter") || isIgnoredJID("123@s.whatsapp.net") {
		t.Fatal("isIgnoredJID mismatch")
	}
	if !isValidJID("12345@s.whatsapp.net") || isValidJID("bad") || isValidJID("@g.us") || isValidJID("123@") || isValidJID("123@a..b") || isValidJID("123@BAD") {
		t.Fatal("isValidJID mismatch")
	}
	if !isValidMessageID("abc-123") || isValidMessageID("") || isValidMessageID(".") || isValidMessageID("..") {
		t.Fatal("isValidMessageID mismatch")
	}
	if got := chatType("123@g.us"); got != core.ChannelTypeGroupChat {
		t.Fatalf("group chatType: got %q", got)
	}
	if got := chatType("123@s.whatsapp.net"); got != core.ChannelTypeChat1a1 {
		t.Fatalf("direct chatType: got %q", got)
	}
	if got := messagingID(""); got != "" {
		t.Fatalf("empty messagingID: got %q", got)
	}
	if got := messagingID("123@g.us"); got != RefPrefix+":123@g.us" {
		t.Fatalf("messagingID: got %q", got)
	}
}

func TestPhoneAndTargetJIDHelpers(t *testing.T) {
	if got := phoneFromJID("123@g.us"); got != "" {
		t.Fatalf("group phoneFromJID: got %q", got)
	}
	if got := phoneFromJID("abc@s.whatsapp.net"); got != "" {
		t.Fatalf("non-digit phoneFromJID: got %q", got)
	}
	if got := phoneFromJID("33612345678@s.whatsapp.net"); got != "+33612345678" {
		t.Fatalf("valid phoneFromJID: got %q", got)
	}
	if got := explicitPhone(""); got != "" {
		t.Fatalf("empty explicitPhone: got %q", got)
	}
	if got := explicitPhone("+33 6 12 34 56 78"); got != "+33612345678" {
		t.Fatalf("plus explicitPhone: got %q", got)
	}
	if got := explicitPhone("1234"); got != "" {
		t.Fatalf("short explicitPhone: got %q", got)
	}
	if got := explicitPhone("33 6 12 34 56 78"); got != "+33612345678" {
		t.Fatalf("digits explicitPhone: got %q", got)
	}

	if _, ok := parseJIDFromRef("   ", "FR"); ok {
		t.Fatal("expected blank ref to fail")
	}
	if jid, ok := parseJIDFromRef("+33612345678", ""); !ok || jid != "33612345678@s.whatsapp.net" {
		t.Fatalf("parseJIDFromRef phone: (%q, %v)", jid, ok)
	}
	if jid, ok := parseJIDFromRef(RefPrefix+":999:1@G.US", ""); !ok || jid != "999@g.us" {
		t.Fatalf("parseJIDFromRef jid: (%q, %v)", jid, ok)
	}

	if jid, ok := targetJIDFromChatTarget(core.ChatTarget{By: "telephone", Phone: "+33612345678"}, "FR"); !ok || jid != "33612345678@s.whatsapp.net" {
		t.Fatalf("targetJIDFromChatTarget phone: (%q, %v)", jid, ok)
	}
	if jid, ok := targetJIDFromChatTarget(core.ChatTarget{User: "777@g.us"}, "FR"); !ok || jid != "777@g.us" {
		t.Fatalf("targetJIDFromChatTarget user: (%q, %v)", jid, ok)
	}
	if _, ok := targetJIDFromChatTarget(core.ChatTarget{}, "FR"); ok {
		t.Fatal("expected empty target to fail")
	}
}
