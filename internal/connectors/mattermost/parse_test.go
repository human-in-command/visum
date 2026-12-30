package mattermost

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestChannelTypeMappingAndReferences(t *testing.T) {
	cases := []struct {
		mmType string
		want   string
		ok     bool
	}{
		{"D", core.ChannelTypeChat1a1, true},
		{"G", core.ChannelTypeGroupChat, true},
		{"P", core.ChannelTypeTeam, true},
		{"O", core.ChannelTypeTeam, true},
		{"X", "", false},
	}
	for _, tc := range cases {
		got, ok := channelTypeFor(tc.mmType)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("channelTypeFor(%q) = (%q, %v), want (%q, %v)", tc.mmType, got, ok, tc.want, tc.ok)
		}
	}

	if _, ok := parseChannel(mmChannel{ID: "ch1", Type: "O", DeleteAt: 100}, nil, ""); ok {
		t.Fatal("expected deleted channel to be ignored")
	}

	if ch, root, ok := parseSendTarget("mm:ch1"); !ok || ch != "ch1" || root != "" {
		t.Fatalf("unexpected parseSendTarget channel: %q %q %v", ch, root, ok)
	}
	if ch, root, ok := parseSendTarget("mm:ch1:post1"); !ok || ch != "ch1" || root != "post1" {
		t.Fatalf("unexpected parseSendTarget thread: %q %q %v", ch, root, ok)
	}
	for _, bad := range []string{"", "ch1", "mm:", "mm:../etc", "mm:ch1/post1", "mm:ch1:post1:extra"} {
		if _, _, ok := parseSendTarget(bad); ok {
			t.Fatalf("expected invalid target for %q", bad)
		}
	}
}

func TestParsePostAndMentionsOwner(t *testing.T) {
	post := mmPost{
		ID:        "post_1",
		CreateAt:  1768464000000,
		UpdateAt:  1768464060000,
		EditAt:    1768464060000,
		UserID:    "user_alex",
		ChannelID: "chan_grp",
		RootID:    "post_root",
		Message:   "Hello @Owner.Demo, please check",
	}
	msg, ok := parsePost(post, "", core.ChannelTypeGroupChat, "user_owner", "owner.demo", nil)
	if !ok {
		t.Fatal("expected valid post")
	}
	if msg.Ref != "mm:chan_grp:post_1" || msg.ChannelRef != "mm:chan_grp" || msg.ReplyToRef != "mm:chan_grp:post_root" {
		t.Fatalf("unexpected refs: %+v", msg)
	}
	if msg.EditedAt != "2026-01-15T08:01:00Z" || msg.ReceivedAt != "2026-01-15T08:00:00Z" {
		t.Fatalf("unexpected timestamps: received=%s edited=%s", msg.ReceivedAt, msg.EditedAt)
	}
	if msg.FromOwner {
		t.Fatal("expected FromOwner=false")
	}
	if msg.MentionsOwner == nil || !*msg.MentionsOwner {
		t.Fatalf("expected MentionsOwner=true, got %v", msg.MentionsOwner)
	}

	deleted := post
	deleted.DeleteAt = 1768464090000
	if _, ok := parsePost(deleted, "", core.ChannelTypeGroupChat, "user_owner", "owner.demo", nil); ok {
		t.Fatal("expected deleted post to be ignored")
	}

	sys := post
	sys.Type = "system_join_channel"
	if _, ok := parsePost(sys, "", core.ChannelTypeGroupChat, "user_owner", "owner.demo", nil); ok {
		t.Fatal("expected system post to be ignored")
	}

	mentionCases := []struct {
		channelType string
		username    string
		body        string
		wantNil     bool
		wantVal     bool
	}{
		{core.ChannelTypeChat1a1, "owner", "hi @owner", true, false},
		{core.ChannelTypeGroupChat, "", "hi @owner", true, false},
		{core.ChannelTypeGroupChat, "owner", "hi @all and @channel and @here", false, false},
		{core.ChannelTypeTeam, "owner", "mail alice@owner.com", false, false},
		{core.ChannelTypeTeam, "owner", "hi @owner2", false, false},
		{core.ChannelTypeTeam, "owner", "ping @OWNER!", false, true},
		{core.ChannelTypeTeam, "owner", "hi @owner.other", false, false},
		{core.ChannelTypeTeam, "owner", "hi @owner.2", false, false},
		{core.ChannelTypeTeam, "owner", "hi @owner._x", false, false},
		{core.ChannelTypeTeam, "owner", "merci @owner.", false, true},
		{core.ChannelTypeTeam, "owner", "merci @owner. A demain", false, true},
		{core.ChannelTypeTeam, "owner", "(merci @owner.)", false, true},
		{core.ChannelTypeTeam, "owner.other", "hi @owner.other.", false, true},
	}
	for _, tc := range mentionCases {
		got := computeMentionsOwner(tc.channelType, tc.username, tc.body)
		if tc.wantNil {
			if got != nil {
				t.Fatalf("body %q: expected nil, got %v", tc.body, *got)
			}
			continue
		}
		if got == nil || *got != tc.wantVal {
			t.Fatalf("body %q: expected %v, got %v", tc.body, tc.wantVal, got)
		}
	}

	long := post
	long.Message = strings.Repeat("a", core.SourceBodyMaxRunes+50)
	longMsg, ok := parsePost(long, "", core.ChannelTypeChat1a1, "user_owner", "owner", nil)
	if !ok || len([]rune(longMsg.Body)) != core.SourceBodyMaxRunes {
		t.Fatalf("expected truncated body, got len=%d", len([]rune(longMsg.Body)))
	}
}
