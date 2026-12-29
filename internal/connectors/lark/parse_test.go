package lark

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestParseReferencesAndValidation(t *testing.T) {
	if id, ok := parseChatRef("lk:oc_chat_1"); !ok || id != "oc_chat_1" {
		t.Fatalf("parseChatRef valid: %q %t", id, ok)
	}
	for _, bad := range []string{"", "oc_chat_1", "lk:", "lk:a/b", "lk:a..b", "lk:a?b", "lk:a#b", "lk:a b", "lk:a\x00b"} {
		if _, ok := parseChatRef(bad); ok {
			t.Fatalf("expected parseChatRef(%q) to fail", bad)
		}
	}

	if cid, mid, ok := parseMessageRef("lk:oc_1/om_2"); !ok || cid != "oc_1" || mid != "om_2" {
		t.Fatalf("parseMessageRef valid: %q %q %t", cid, mid, ok)
	}
	for _, bad := range []string{"", "lk:oc_1", "lk:oc_1/", "lk:/om_2", "lk:oc_1/om_2/extra", "lk:../om_2", "wa:oc_1/om_2"} {
		if _, _, ok := parseMessageRef(bad); ok {
			t.Fatalf("expected parseMessageRef(%q) to fail", bad)
		}
	}

	if kind, key, ok := parseAttachmentID("file:file_v3_1"); !ok || kind != "file" || key != "file_v3_1" {
		t.Fatalf("parseAttachmentID file: %q %q %t", kind, key, ok)
	}
	if kind, key, ok := parseAttachmentID("image:img_v3_1"); !ok || kind != "image" || key != "img_v3_1" {
		t.Fatalf("parseAttachmentID image: %q %q %t", kind, key, ok)
	}
	if kind, key, ok := parseAttachmentID("audio:file_v3_2"); !ok || kind != "file" || key != "file_v3_2" {
		t.Fatalf("parseAttachmentID audio: %q %q %t", kind, key, ok)
	}
	for _, bad := range []string{"", "file:", "other:k1", "file:a/b", "image:.."} {
		if _, _, ok := parseAttachmentID(bad); ok {
			t.Fatalf("expected parseAttachmentID(%q) to fail", bad)
		}
	}
}

func TestParseMessageTypesAndMentions(t *testing.T) {
	if got := channelTypeForMode("p2p"); got != core.ChannelTypeChat1a1 {
		t.Fatalf("p2p channel type: %q", got)
	}
	for _, mode := range []string{"group", "topic", ""} {
		if got := channelTypeForMode(mode); got != core.ChannelTypeGroupChat {
			t.Fatalf("%q channel type: %q", mode, got)
		}
	}

	t.Run("text with mentions and strict sender attribution", func(t *testing.T) {
		raw := rawMessage{
			MessageID:  "om_1",
			ChatID:     "oc_grp",
			ParentID:   "om_0",
			MsgType:    "text",
			CreateTime: "1768467900000",
			UpdateTime: "1768468000000",
			Updated:    true,
			Sender:     rawSender{ID: "ou_other", IDType: "open_id", SenderType: "user"},
			Body:       rawMessageBody{Content: `{"text":"@_user_1 hi @_all"}`},
			Mentions: []rawMention{
				{Key: "@_user_1", ID: "ou_owner", IDType: "open_id", Name: "Camille Demo"},
				{Key: "@_all", ID: "all", IDType: "open_id", Name: "All"},
			},
		}
		msg, ok := parseMessage(raw, "", core.ChannelTypeGroupChat, "ou_owner", "Camille Demo")
		if !ok {
			t.Fatal("expected text message to parse")
		}
		if msg.Ref != "lk:oc_grp/om_1" || msg.ChannelRef != "lk:oc_grp" || msg.ReplyToRef != "lk:oc_grp/om_0" {
			t.Fatalf("unexpected refs: %+v", msg)
		}
		if msg.Body != "@Camille Demo hi @All" || msg.ReceivedAt != "2026-01-15T09:05:00Z" || msg.EditedAt != "2026-01-15T09:06:40Z" {
			t.Fatalf("unexpected body/time: %+v", msg)
		}
		if msg.FromOwner || msg.Author.MessagingID != "lk:ou_other" {
			t.Fatalf("unexpected attribution: %+v", msg)
		}
		if msg.MentionsOwner == nil || !*msg.MentionsOwner {
			t.Fatalf("expected MentionsOwner=true: %+v", msg.MentionsOwner)
		}
	})

	t.Run("at-all alone gives MentionsOwner false in group", func(t *testing.T) {
		raw := rawMessage{
			MessageID:  "om_2",
			ChatID:     "oc_grp",
			MsgType:    "text",
			CreateTime: "1768467900000",
			Sender:     rawSender{ID: "ou_other", SenderType: "user"},
			Body:       rawMessageBody{Content: `{"text":"@_all heads up"}`},
			Mentions:   []rawMention{{Key: "@_all", ID: "all", Name: "All"}},
		}
		msg, ok := parseMessage(raw, "", core.ChannelTypeGroupChat, "ou_owner", "")
		if !ok || msg.MentionsOwner == nil || *msg.MentionsOwner {
			t.Fatalf("expected MentionsOwner=false for @_all, got %+v", msg.MentionsOwner)
		}
	})

	t.Run("p2p or unknown owner leaves MentionsOwner nil", func(t *testing.T) {
		raw := rawMessage{
			MessageID:  "om_3",
			ChatID:     "oc_p2p",
			MsgType:    "text",
			CreateTime: "1768467900000",
			Sender:     rawSender{ID: "ou_owner", SenderType: "user"},
			Body:       rawMessageBody{Content: `{"text":"hello"}`},
			Mentions:   []rawMention{{Key: "@_user_1", ID: "ou_owner", Name: "Camille"}},
		}
		p2p, ok := parseMessage(raw, "", core.ChannelTypeChat1a1, "ou_owner", "Camille")
		if !ok || !p2p.FromOwner || p2p.MentionsOwner != nil {
			t.Fatalf("unexpected p2p message: %+v", p2p)
		}
		noOwner, ok := parseMessage(raw, "", core.ChannelTypeGroupChat, "", "")
		if !ok || noOwner.FromOwner || noOwner.MentionsOwner != nil {
			t.Fatalf("unexpected unknown-owner group message: %+v", noOwner)
		}
	})

	t.Run("post rich text direct and locale wrapped", func(t *testing.T) {
		postJSON := `{"en_us":{"title":"Weekly Plan","content":[[{"tag":"text","text":"See "},{"tag":"a","text":"Spec","href":"https://example.test/spec"},{"tag":"text","text":" "},{"tag":"at","user_id":"ou_1","user_name":"Alex"}],[{"tag":"md","text":"**Done**"},{"tag":"img","image_key":"img_v3_9"}]]}}`
		raw := rawMessage{
			MessageID:  "om_post",
			ChatID:     "oc_grp",
			MsgType:    "post",
			CreateTime: "1768467900000",
			Sender:     rawSender{ID: "ou_other", SenderType: "user"},
			Body:       rawMessageBody{Content: postJSON},
		}
		msg, ok := parseMessage(raw, "", core.ChannelTypeGroupChat, "ou_owner", "")
		if !ok {
			t.Fatal("expected post message to parse")
		}
		wantBody := "Weekly Plan\nSee Spec (https://example.test/spec) @Alex\n**Done**"
		if msg.Body != wantBody {
			t.Fatalf("post body:\ngot  %q\nwant %q", msg.Body, wantBody)
		}
		if !msg.HasAttachments || len(msg.Attachments) != 1 || msg.Attachments[0].ID != "image:img_v3_9" {
			t.Fatalf("unexpected post attachments: %+v", msg.Attachments)
		}
	})

	t.Run("media attachments and degraded types", func(t *testing.T) {
		cases := []struct {
			msgType  string
			content  string
			wantBody string
			wantID   string
		}{
			{"file", `{"file_key":"file_1","file_name":"../budget.pdf"}`, "[file: budget.pdf]", "file:file_1"},
			{"image", `{"image_key":"img_1"}`, "[image]", "image:img_1"},
			{"audio", `{"file_key":"aud_1"}`, "[audio]", "file:aud_1"},
			{"media", `{"file_key":"vid_1","file_name":"clip.mp4"}`, "[media: clip.mp4]", "file:vid_1"},
			{"interactive", `{"header":{"title":{"content":"Approval"}}}`, "[interactive: Approval]", ""},
			{"share_chat", `{"chat_id":"oc_2"}`, "[shared chat]", ""},
			{"share_user", `{"user_id":"ou_2"}`, "[shared contact]", ""},
			{"future_custom", `{}`, "[lark:future_custom]", ""},
		}
		for _, tc := range cases {
			raw := rawMessage{
				MessageID:  "om_x",
				ChatID:     "oc_1",
				MsgType:    tc.msgType,
				CreateTime: "1768467900000",
				Sender:     rawSender{ID: "ou_1", SenderType: "user"},
				Body:       rawMessageBody{Content: tc.content},
			}
			msg, ok := parseMessage(raw, "", core.ChannelTypeChat1a1, "ou_owner", "")
			if !ok {
				t.Fatalf("%s did not parse", tc.msgType)
			}
			if msg.Body != tc.wantBody {
				t.Fatalf("%s body: got %q want %q", tc.msgType, msg.Body, tc.wantBody)
			}
			if tc.wantID != "" && (!msg.HasAttachments || len(msg.Attachments) != 1 || msg.Attachments[0].ID != tc.wantID) {
				t.Fatalf("%s attachments: %+v", tc.msgType, msg.Attachments)
			}
		}
	})

	t.Run("deleted message skipped and long body truncated", func(t *testing.T) {
		deleted := rawMessage{
			MessageID:  "om_del",
			ChatID:     "oc_1",
			MsgType:    "text",
			CreateTime: "1768467900000",
			Deleted:    true,
			Body:       rawMessageBody{Content: `{"text":"gone"}`},
		}
		if _, ok := parseMessage(deleted, "", core.ChannelTypeChat1a1, "ou_owner", ""); ok {
			t.Fatal("expected deleted message to be skipped")
		}

		longText := strings.Repeat("é", core.SourceBodyMaxRunes+25)
		longRaw := rawMessage{
			MessageID:  "om_long",
			ChatID:     "oc_1",
			MsgType:    "text",
			CreateTime: "1768467900000",
			Sender:     rawSender{ID: "ou_1", SenderType: "user"},
			Body:       rawMessageBody{Content: `{"text":"` + longText + `"}`},
		}
		longMsg, ok := parseMessage(longRaw, "", core.ChannelTypeChat1a1, "ou_owner", "")
		if !ok || len([]rune(longMsg.Body)) != core.SourceBodyMaxRunes {
			t.Fatalf("expected truncated length %d, got %d", core.SourceBodyMaxRunes, len([]rune(longMsg.Body)))
		}
	})
}
