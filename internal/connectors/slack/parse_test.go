package slack

import (
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const (
	testOwnerID  = "U_OWNER"
	testOtherID  = "U_ALEX"
	testThreadTS = "1768464000.000100"
	testReplyTS  = "1768464100.000200"
)

func TestIDAndTimestampValidation(t *testing.T) {
	validIDs := []string{"C_1", "U-2", "D0A1B2", strings.Repeat("a", 64)}
	for _, id := range validIDs {
		if !isValidID(id) {
			t.Fatalf("isValidID(%q) = false, want true", id)
		}
	}
	invalidIDs := []string{"", "a/b", "a:b", "..", "a b", "é", strings.Repeat("a", 65)}
	for _, id := range invalidIDs {
		if isValidID(id) {
			t.Fatalf("isValidID(%q) = true, want false", id)
		}
	}
	validTS := []string{"1768464000.000100", "1.1", "123456789012345.123456789"}
	for _, ts := range validTS {
		if !isValidTS(ts) {
			t.Fatalf("isValidTS(%q) = false, want true", ts)
		}
	}
	invalidTS := []string{"", "1768464000", "1768464000.", ".5", "1234567890123456.1", "1.1234567890", "12a.1", "-1.0"}
	for _, ts := range invalidTS {
		if isValidTS(ts) {
			t.Fatalf("isValidTS(%q) = true, want false", ts)
		}
	}
}

func TestParseTSIsExactUTC(t *testing.T) {
	got, ok := parseTS("1768464000.000100")
	if !ok {
		t.Fatal("parseTS rejected a valid timestamp")
	}
	want := time.Unix(1768464000, 100000).UTC()
	if !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("parseTS = %v, want %v", got, want)
	}
	if core.ToUTCISO(got) == "" {
		t.Fatal("ToUTCISO returned an empty date")
	}
}

func TestCompareTSIsNumeric(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1768464000.000100", "1768464000.000100", 0},
		{"999.0", "1000.0", -1},
		{"1768464000.9", "1768464000.10", 1},
		{"1768464001.000000001", "1768464001.000000002", -1},
	}
	for _, tc := range cases {
		if got := compareTS(tc.a, tc.b); got != tc.want {
			t.Fatalf("compareTS(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestChannelKindsFollowTheSlackOrder(t *testing.T) {
	cases := []struct {
		name string
		ch   slackChannel
		want string
		ok   bool
	}{
		{"direct message", slackChannel{ID: "D_1", IsIM: true, User: testOtherID}, core.ChannelTypeChat1a1, true},
		{"private direct message stays direct", slackChannel{ID: "D_1", IsIM: true, IsPrivate: true}, core.ChannelTypeChat1a1, true},
		{"multi-person message", slackChannel{ID: "G_1", IsMPIM: true}, core.ChannelTypeGroupChat, true},
		{"public channel", slackChannel{ID: "C_1", IsChannel: true}, core.ChannelTypeTeam, true},
		{"legacy group", slackChannel{ID: "G_2", IsGroup: true}, core.ChannelTypeTeam, true},
		{"private channel", slackChannel{ID: "C_2", IsPrivate: true}, core.ChannelTypeTeam, true},
		{"archived channel ignored", slackChannel{ID: "C_3", IsChannel: true, IsArchived: true}, "", false},
		{"unknown kind ignored", slackChannel{ID: "X_1"}, "", false},
	}
	for _, tc := range cases {
		got, ok := channelTypeFor(tc.ch)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("%s: channelTypeFor = (%q, %v), want (%q, %v)", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestReferencesRoundTrip(t *testing.T) {
	if chatRef("C_1") != "sl:C_1" || messageRef("C_1", testThreadTS) != "sl:C_1:"+testThreadTS || userRef("U_1") != "sl:U_1" {
		t.Fatal("reference format changed")
	}
	if id, ok := parseChatRef("sl:C_1"); !ok || id != "C_1" {
		t.Fatalf("parseChatRef(sl:C_1) = (%q, %v)", id, ok)
	}
	refused := []string{"sl:C_1:" + testThreadTS, "mm:C_1", "sl:C/1", "sl:"}
	for _, raw := range refused {
		if _, ok := parseChatRef(raw); ok {
			t.Fatalf("parseChatRef(%q) accepted a bad chat reference", raw)
		}
	}
	channelID, thread, ok := parseSendTarget("sl:C_1:" + testThreadTS)
	if !ok || channelID != "C_1" || thread != testThreadTS {
		t.Fatalf("thread target = (%q, %q, %v)", channelID, thread, ok)
	}
	channelID, thread, ok = parseSendTarget("sl:C_1")
	if !ok || channelID != "C_1" || thread != "" {
		t.Fatalf("channel target = (%q, %q, %v)", channelID, thread, ok)
	}
	for _, raw := range []string{"sl:C_1:not-a-ts", "sl:C_1:", "sl:bad/id", "mm:C_1"} {
		if _, _, ok := parseSendTarget(raw); ok {
			t.Fatalf("parseSendTarget(%q) accepted a bad target", raw)
		}
	}
}

func testScope(chType, ownerID string) messageScope {
	return messageScope{
		channelID:   "C_1",
		channelType: chType,
		ownerID:     ownerID,
		people: map[string]core.SourcePerson{
			testOtherID: {Name: "Alex Test", MessagingID: "sl:" + testOtherID},
		},
	}
}

func TestMentionsOwnerOnlyOnTheOwnerID(t *testing.T) {
	cases := []struct {
		name string
		text string
		want *bool
	}{
		{"plain mention", "ping <@U_OWNER>", boolPtr(true)},
		{"mention with a label", "ping <@U_OWNER|camille>", boolPtr(true)},
		{"another user with a prefix-sharing id", "ping <@U_OWNER2>", boolPtr(false)},
		{"here", "<!here> standup", boolPtr(false)},
		{"channel", "<!channel> standup", boolPtr(false)},
		{"everyone", "<!everyone> standup", boolPtr(false)},
		{"user group", "<!subteam^S123> standup", boolPtr(false)},
		{"no mention", "plain text", boolPtr(false)},
	}
	for _, tc := range cases {
		msg := slackMessage{TS: testThreadTS, User: testOtherID, Text: tc.text}
		parsed, ok := parseMessage(msg, testScope(core.ChannelTypeTeam, testOwnerID))
		if !ok {
			t.Fatalf("%s: message dropped", tc.name)
		}
		if !sameMention(parsed.MentionsOwner, tc.want) {
			t.Fatalf("%s: MentionsOwner = %v, want %v", tc.name, deref(parsed.MentionsOwner), deref(tc.want))
		}
	}
}

func TestMentionsOwnerIsUnknownWhereItCannotBeTold(t *testing.T) {
	msg := slackMessage{TS: testThreadTS, User: testOtherID, Text: "<@U_OWNER>"}
	direct, _ := parseMessage(msg, testScope(core.ChannelTypeChat1a1, testOwnerID))
	if direct.MentionsOwner != nil {
		t.Fatal("a direct message carries no mention flag")
	}
	noOwner, _ := parseMessage(msg, testScope(core.ChannelTypeTeam, ""))
	if noOwner.MentionsOwner != nil {
		t.Fatal("without an owner ID the mention is unknown")
	}
	group, _ := parseMessage(msg, testScope(core.ChannelTypeGroupChat, testOwnerID))
	if group.MentionsOwner == nil || !*group.MentionsOwner {
		t.Fatal("a group mention of the owner must be true")
	}
}

func TestSystemSubtypesAreDropped(t *testing.T) {
	dropped := []string{
		"channel_join", "channel_leave", "channel_topic", "channel_purpose", "channel_name",
		"channel_archive", "channel_unarchive", "group_join", "group_leave", "message_deleted",
		"tombstone", "pinned_item", "bot_message", "some_unknown_subtype",
	}
	for _, subtype := range dropped {
		msg := slackMessage{Subtype: subtype, TS: testThreadTS, User: testOtherID, Text: "x"}
		if _, ok := parseMessage(msg, testScope(core.ChannelTypeTeam, testOwnerID)); ok {
			t.Fatalf("subtype %q must be dropped", subtype)
		}
	}
	kept := []string{"", "thread_broadcast", "file_share", "me_message"}
	for _, subtype := range kept {
		msg := slackMessage{Subtype: subtype, TS: testThreadTS, User: testOtherID, Text: "x"}
		if _, ok := parseMessage(msg, testScope(core.ChannelTypeTeam, testOwnerID)); !ok {
			t.Fatalf("subtype %q must be kept", subtype)
		}
	}
}

func TestInvalidMessagesAreDropped(t *testing.T) {
	scope := testScope(core.ChannelTypeTeam, testOwnerID)
	cases := map[string]slackMessage{
		"no timestamp":     {TS: "", User: testOtherID, Text: "x"},
		"bad timestamp":    {TS: "not-a-ts", User: testOtherID, Text: "x"},
		"no author":        {TS: testThreadTS, User: "", Text: "x"},
		"malformed author": {TS: testThreadTS, User: "U/1", Text: "x"},
	}
	for name, msg := range cases {
		if _, ok := parseMessage(msg, scope); ok {
			t.Fatalf("%s: message must be dropped", name)
		}
	}
}

func TestEditedAndThreadReferences(t *testing.T) {
	scope := testScope(core.ChannelTypeTeam, testOwnerID)
	edited := slackMessage{
		TS: testThreadTS, User: testOtherID, Text: "x",
		Edited: &slackEdited{TS: testReplyTS},
	}
	parsed, ok := parseMessage(edited, scope)
	if !ok || parsed.EditedAt == "" {
		t.Fatalf("edited message: ok=%v EditedAt=%q", ok, parsed.EditedAt)
	}
	reply := slackMessage{TS: testReplyTS, ThreadTS: testThreadTS, User: testOtherID, Text: "x"}
	parsed, _ = parseMessage(reply, scope)
	if parsed.ReplyToRef != "sl:C_1:"+testThreadTS {
		t.Fatalf("ReplyToRef = %q", parsed.ReplyToRef)
	}
	root := slackMessage{TS: testThreadTS, ThreadTS: testThreadTS, User: testOtherID, Text: "x"}
	parsed, _ = parseMessage(root, scope)
	if parsed.ReplyToRef != "" {
		t.Fatalf("a thread root must not reply to itself: %q", parsed.ReplyToRef)
	}
}

func TestFromOwnerIsTheIDNeverTheName(t *testing.T) {
	scope := testScope(core.ChannelTypeTeam, testOwnerID)
	owned := slackMessage{TS: testThreadTS, User: testOwnerID, Text: "x"}
	parsed, _ := parseMessage(owned, scope)
	if !parsed.FromOwner {
		t.Fatal("a message from the owner ID must be from the owner")
	}
	impostor := slackMessage{TS: testThreadTS, User: testOtherID, Text: "x"}
	impostor.Text = "I am camille"
	parsed, _ = parseMessage(impostor, scope)
	if parsed.FromOwner {
		t.Fatal("a display name must never make a message from the owner")
	}
	noOwner, _ := parseMessage(owned, testScope(core.ChannelTypeTeam, ""))
	if noOwner.FromOwner {
		t.Fatal("without a known owner no message is from the owner")
	}
}

func TestAuthorsAreResolvedOrFallBackToTheReference(t *testing.T) {
	scope := testScope(core.ChannelTypeTeam, testOwnerID)
	known, _ := parseMessage(slackMessage{TS: testThreadTS, User: testOtherID, Text: "x"}, scope)
	if known.Author.Name != "Alex Test" || known.Author.MessagingID != "sl:"+testOtherID {
		t.Fatalf("known author = %+v", known.Author)
	}
	unknown, _ := parseMessage(slackMessage{TS: testThreadTS, User: "U_STRANGER", Text: "x"}, scope)
	if unknown.Author.Name != "" || unknown.Author.MessagingID != "sl:U_STRANGER" {
		t.Fatalf("unknown author = %+v", unknown.Author)
	}
}

func TestParseMessagesSortsByReceipt(t *testing.T) {
	msgs := []slackMessage{
		{TS: testReplyTS, User: testOtherID, Text: "later"},
		{TS: testThreadTS, User: testOtherID, Text: "earlier"},
	}
	out := parseMessages(msgs, testScope(core.ChannelTypeTeam, testOwnerID))
	if len(out) != 2 || out[0].Body != "earlier" || out[1].Body != "later" {
		t.Fatalf("unexpected order: %+v", out)
	}
	long := strings.Repeat("é", core.SourceBodyMaxRunes+10)
	truncated := parseMessages([]slackMessage{{TS: testThreadTS, User: testOtherID, Text: long}}, testScope(core.ChannelTypeTeam, testOwnerID))
	if got := len([]rune(truncated[0].Body)); got > core.SourceBodyMaxRunes {
		t.Fatalf("body has %d runes, want at most %d", got, core.SourceBodyMaxRunes)
	}
}

func TestParseMessageDecodesEntitiesOnce(t *testing.T) {
	scope := testScope(core.ChannelTypeTeam, testOwnerID)
	msg := slackMessage{TS: testThreadTS, User: testOtherID, Text: "A &amp; B &lt;tag&gt; &amp;lt; &lt;@U_OWNER&gt;"}
	parsed, ok := parseMessage(msg, scope)
	if !ok {
		t.Fatal("message dropped")
	}
	if want := "A & B <tag> &lt; <@U_OWNER>"; parsed.Body != want {
		t.Fatalf("Body = %q, want %q", parsed.Body, want)
	}
	if !sameMention(parsed.MentionsOwner, boolPtr(false)) {
		t.Fatal("an escaped token typed as text is not a mention")
	}
	msg.Text = "&lt;hi&gt; <@U_OWNER>"
	parsed, _ = parseMessage(msg, scope)
	if !sameMention(parsed.MentionsOwner, boolPtr(true)) {
		t.Fatal("a real mention token is a mention")
	}
}

func TestParseMessagesOrdersWithinTheSameSecond(t *testing.T) {
	msgs := []slackMessage{
		{TS: "1768464000.000200", User: testOtherID, Text: "second"},
		{TS: "1768464000.000100", User: testOtherID, Text: "first"},
	}
	out := parseMessages(msgs, testScope(core.ChannelTypeTeam, testOwnerID))
	if len(out) != 2 || out[0].Body != "first" || out[1].Body != "second" {
		t.Fatalf("unexpected order: %+v", out)
	}
	if msgs[0].Text != "second" {
		t.Fatal("the input slice must not be reordered")
	}
}

func TestOldestTSPicksTheSmallestValidTimestamp(t *testing.T) {
	msgs := []slackMessage{{TS: testReplyTS}, {TS: "bad"}, {TS: testThreadTS}}
	if got := oldestTS(msgs); got != testThreadTS {
		t.Fatalf("oldestTS = %q, want %q", got, testThreadTS)
	}
	if oldestISO([]slackMessage{{TS: "bad"}}) != "" {
		t.Fatal("no valid timestamp must give no date")
	}
}

func boolPtr(v bool) *bool { return &v }

func deref(v *bool) any {
	if v == nil {
		return nil
	}
	return *v
}

func sameMention(got, want *bool) bool {
	if got == nil || want == nil {
		return got == want
	}
	return *got == *want
}
