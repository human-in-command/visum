package slack

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const (
	testOwnerUser = `{"ok":true,"user_id":"U_OWNER","user":"camille"}`
	testThreadMsg = `{"ts":"1768464000.000100","user":"U_ALEX","text":"Ping <@U_OWNER>","reply_count":1,"latest_reply":"1768464100.000200"}`
	testReplyMsg  = `{"ts":"1768464100.000200","thread_ts":"1768464000.000100","user":"U_OWNER","text":"ok"}`
	testDMMsg     = `{"ts":"1768464200.000300","user":"U_ALEX","text":"hello"}`
	testAlexUser  = `{"ok":true,"user":{"id":"U_ALEX","name":"alex","profile":{"display_name":"Alex Test"}}}`
	testOwnerInfo = `{"ok":true,"user":{"id":"U_OWNER","name":"camille"}}`
	testChannels  = `{"ok":true,"channels":[` +
		`{"id":"C_1","name":"project","is_channel":true},` +
		`{"id":"D_1","is_im":true,"user":"U_ALEX"}],` +
		`"response_metadata":{"next_cursor":""}}`
)

func historyBody(messages ...string) string {
	return `{"ok":true,"messages":[` + strings.Join(messages, ",") + `],"has_more":false}`
}

func repliesBody(messages ...string) string {
	return `{"ok":true,"messages":[` + strings.Join(messages, ",") + `]}`
}

func firstPassRoutes() map[string]fakeAnswer {
	return map[string]fakeAnswer{
		"auth.test":                         okAnswer(testOwnerUser),
		"users.conversations":               okAnswer(testChannels),
		"conversations.history?channel=C_1": okAnswer(historyBody(testThreadMsg)),
		"conversations.history?channel=D_1": okAnswer(historyBody(testDMMsg)),
		"conversations.replies":             okAnswer(repliesBody(testThreadMsg, testReplyMsg)),
		"users.info?user=U_ALEX":            okAnswer(testAlexUser),
		"users.info?user=U_OWNER":           okAnswer(testOwnerInfo),
	}
}

func collectWith(t *testing.T, routes map[string]fakeAnswer, cursors core.ConnectorCursors) (core.Collection, error) {
	t.Helper()
	c, err := openWithFake(t, "", &fakeSlack{routes: routes})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return c.Collect(context.Background(), core.CollectRequest{Cursors: cursors})
}

func TestCollectFirstPassReadsThreadsAndNames(t *testing.T) {
	col, err := collectWith(t, firstPassRoutes(), nil)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if !col.FirstPass || !slices.Equal(col.InitialSections, []string{"chats", "canaux_equipe"}) {
		t.Fatalf("first pass markers: FirstPass=%v sections=%v", col.FirstPass, col.InitialSections)
	}
	if len(col.Channels) != 2 || len(col.Messages) != 3 || len(col.Warnings) != 0 {
		t.Fatalf("counts: channels=%d messages=%d warnings=%v", len(col.Channels), len(col.Messages), col.Warnings)
	}
	bodies := make([]string, 0, len(col.Messages))
	for _, msg := range col.Messages {
		bodies = append(bodies, msg.Body)
	}
	if !slices.Equal(bodies, []string{"Ping @camille", "ok", "hello"}) {
		t.Fatalf("messages not sorted by receipt: %v", bodies)
	}
	reply := col.Messages[1]
	if reply.ReplyToRef != "sl:C_1:1768464000.000100" || !reply.FromOwner {
		t.Fatalf("reply = %+v", reply)
	}
	if col.Messages[0].MentionsOwner == nil || !*col.Messages[0].MentionsOwner {
		t.Fatal("the channel message names the owner")
	}
	if col.Messages[2].MentionsOwner != nil {
		t.Fatal("a direct message carries no mention flag")
	}
	if col.Messages[2].Author.Name != "Alex Test" {
		t.Fatalf("author name = %q", col.Messages[2].Author.Name)
	}
	titles := map[string]string{}
	for _, ch := range col.Channels {
		titles[ch.Ref] = ch.Title
	}
	if titles["sl:C_1"] != "project" || titles["sl:D_1"] != "Alex Test" {
		t.Fatalf("channel titles = %v", titles)
	}
	if _, ok := col.Cursors["chats"]; !ok {
		t.Fatal("the chats cursor is written")
	}
}

func TestCollectSecondPassStartsFromTheCursor(t *testing.T) {
	cursors := core.ConnectorCursors{
		"chats": json.RawMessage(`{"sl:C_1":{"oldest_ts":"1768464000.000100","vus":["sl:C_1:1768464000.000100"]}}`),
	}
	routes := firstPassRoutes()
	routes["conversations.history?channel=D_1"] = okAnswer(historyBody())
	fake := &fakeSlack{routes: routes}
	c, err := openWithFake(t, "", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	col, err := c.Collect(context.Background(), core.CollectRequest{Cursors: cursors})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if col.FirstPass || len(col.InitialSections) != 0 {
		t.Fatalf("second pass markers: FirstPass=%v sections=%v", col.FirstPass, col.InitialSections)
	}
	if len(col.Messages) != 1 || col.Messages[0].Body != "ok" {
		t.Fatalf("only the new reply is kept: %+v", col.Messages)
	}
	if fake.callCount("conversations.replies") != 1 {
		t.Fatalf("the thread is read once, calls=%v", fake.calls)
	}
	history := fake.queries["conversations.history"]
	if got := history[0].Get("oldest"); got != "1768204800.000000" {
		t.Fatalf("history oldest = %q", got)
	}
	if history[0].Get("inclusive") != "false" {
		t.Fatalf("history must exclude the cursor itself: %v", history[0])
	}
	if got := fake.queries["conversations.replies"][0].Get("oldest"); got != "1768464000.000100" {
		t.Fatalf("replies oldest = %q", got)
	}
}

func TestCollectDegradesMissingScopeAndKeepsOtherChannels(t *testing.T) {
	routes := map[string]fakeAnswer{
		"auth.test": okAnswer(testOwnerUser),
		"users.conversations": okAnswer(`{"ok":true,"channels":[` +
			`{"id":"C_1","name":"project","is_channel":true},` +
			`{"id":"C_2","name":"forbidden","is_channel":true}]}`),
		"conversations.history?channel=C_1": okAnswer(historyBody(testDMMsg)),
		"conversations.history?channel=C_2": okAnswer(`{"ok":false,"error":"channel_not_found"}`),
		"users.info":                        okAnswer(`{"ok":false,"error":"missing_scope"}`),
	}
	col, err := collectWith(t, routes, nil)
	if err != nil {
		t.Fatalf("a partial failure is a warning: %v", err)
	}
	if len(col.Warnings) != 1 || !strings.HasPrefix(col.Warnings[0], "slack C_2:") {
		t.Fatalf("warnings = %v", col.Warnings)
	}
	if len(col.Messages) != 1 || col.Messages[0].Author.MessagingID != "sl:U_ALEX" || col.Messages[0].Author.Name != "" {
		t.Fatalf("the author falls back to its reference: %+v", col.Messages)
	}
}

func TestCollectGlobalFailureStopsThePass(t *testing.T) {
	cases := map[string]fakeAnswer{
		"invalid token": okAnswer(`{"ok":false,"error":"invalid_auth"}`),
		"rate limited":  okAnswer(`{"ok":false,"error":"ratelimited"}`),
		"http 429":      {status: 429, body: `{"ok":false,"error":"ratelimited"}`},
	}
	for name, answer := range cases {
		routes := firstPassRoutes()
		routes["conversations.history?channel=C_1"] = answer
		_, err := collectWith(t, routes, nil)
		ce := connectorError(t, err)
		if ce.Code != core.CodeAuthRequired && ce.Code != core.CodeRateLimited {
			t.Fatalf("%s: expected a global failure, got %+v", name, ce)
		}
	}
}

func TestCollectFailsWhenEveryChannelFails(t *testing.T) {
	routes := map[string]fakeAnswer{
		"auth.test":                         okAnswer(testOwnerUser),
		"users.conversations":               okAnswer(`{"ok":true,"channels":[{"id":"C_1","is_channel":true}]}`),
		"conversations.history?channel=C_1": okAnswer(`{"ok":false,"error":"channel_not_found"}`),
	}
	_, err := collectWith(t, routes, nil)
	if ce := connectorError(t, err); ce.Code != core.CodeExternal {
		t.Fatalf("expected the channel error, got %+v", ce)
	}
}

func TestCollectWithoutTeamsAndNotesDoNothing(t *testing.T) {
	cursors := core.ConnectorCursors{"chats": json.RawMessage(`{"sl:C_1":{"oldest_ts":"1768464000.000100"}}`)}
	for _, scope := range []core.CollectScope{core.CollectWithoutTeams, core.CollectNotes} {
		fake := &fakeSlack{routes: firstPassRoutes()}
		c, err := openWithFake(t, "", fake)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		col, err := c.Collect(context.Background(), core.CollectRequest{Cursors: cursors, Scope: scope})
		if err != nil {
			t.Fatalf("scope %q: %v", scope, err)
		}
		if len(fake.calls) != 0 || len(col.Messages) != 0 {
			t.Fatalf("scope %q must make no call, calls=%v", scope, fake.calls)
		}
		if string(col.Cursors["chats"]) != string(cursors["chats"]) {
			t.Fatalf("scope %q must keep the cursors", scope)
		}
	}
}

func TestListActiveChannelsPaginates(t *testing.T) {
	fake := &fakeSlack{
		sequence: map[string][]fakeAnswer{
			"users.conversations": {
				okAnswer(`{"ok":true,"channels":[{"id":"C_1","is_channel":true}],"response_metadata":{"next_cursor":"page2"}}`),
				okAnswer(`{"ok":true,"channels":[{"id":"C_2","is_channel":true}],"response_metadata":{"next_cursor":""}}`),
			},
		},
	}
	c, err := openWithFake(t, "", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	channels, err := c.listActiveChannels(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(channels) != 2 {
		t.Fatalf("channels = %+v", channels)
	}
	cursors := []string{}
	for _, query := range fake.queries["users.conversations"] {
		cursors = append(cursors, query.Get("cursor"))
	}
	if !slices.Equal(cursors, []string{"", "page2"}) {
		t.Fatalf("cursors sent = %q", cursors)
	}
	if fake.queries["users.conversations"][0].Get("types") != activeConversationTypes {
		t.Fatalf("types = %q", fake.queries["users.conversations"][0].Get("types"))
	}
}

func messagePage(next string, messages ...string) fakeAnswer {
	return okAnswer(fmt.Sprintf(`{"ok":true,"messages":[%s],"has_more":%t,"response_metadata":{"next_cursor":%q}}`,
		strings.Join(messages, ","), next != "", next))
}

func sentCursors(fake *fakeSlack, method string) []string {
	cursors := []string{}
	for _, query := range fake.queries[method] {
		cursors = append(cursors, query.Get("cursor"))
	}
	return cursors
}

func singleChannelFake(sequence map[string][]fakeAnswer, routes map[string]fakeAnswer) *fakeSlack {
	routes["auth.test"] = okAnswer(testOwnerUser)
	routes["users.conversations"] = okAnswer(`{"ok":true,"channels":[{"id":"C_1","is_channel":true}]}`)
	routes["users.info?user=U_ALEX"] = okAnswer(testAlexUser)
	routes["users.info?user=U_OWNER"] = okAnswer(testOwnerInfo)
	return &fakeSlack{routes: routes, sequence: sequence}
}

func collectFrom(t *testing.T, fake *fakeSlack, cursors core.ConnectorCursors) core.Collection {
	t.Helper()
	c, err := openWithFake(t, "", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	col, err := c.Collect(context.Background(), core.CollectRequest{Cursors: cursors})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	return col
}

func TestCollectFollowsHistoryPages(t *testing.T) {
	fake := singleChannelFake(map[string][]fakeAnswer{
		"conversations.history": {
			messagePage("page2", testDMMsg),
			messagePage("", `{"ts":"1768464000.000100","user":"U_ALEX","text":"older"}`),
		},
	}, map[string]fakeAnswer{})
	col := collectFrom(t, fake, nil)
	if len(col.Messages) != 2 || len(col.Warnings) != 0 {
		t.Fatalf("messages=%+v warnings=%v", col.Messages, col.Warnings)
	}
	if got := sentCursors(fake, "conversations.history"); !slices.Equal(got, []string{"", "page2"}) {
		t.Fatalf("cursors sent = %q", got)
	}
}

func TestCollectFollowsReplyPagesAndKeepsTheParentOnce(t *testing.T) {
	later := `{"ts":"1768464150.000400","thread_ts":"1768464000.000100","user":"U_ALEX","text":"later"}`
	fake := singleChannelFake(map[string][]fakeAnswer{
		"conversations.replies": {
			messagePage("page2", testThreadMsg, testReplyMsg),
			messagePage("", testThreadMsg, later),
		},
	}, map[string]fakeAnswer{"conversations.history": okAnswer(historyBody(testThreadMsg))})
	col := collectFrom(t, fake, nil)
	if len(col.Messages) != 3 || len(col.Warnings) != 0 {
		t.Fatalf("messages=%+v warnings=%v", col.Messages, col.Warnings)
	}
	if got := sentCursors(fake, "conversations.replies"); !slices.Equal(got, []string{"", "page2"}) {
		t.Fatalf("cursors sent = %q", got)
	}
}

func TestCollectThreadRepliesDoNotAdvanceTheChannelCursor(t *testing.T) {
	fake := singleChannelFake(nil, map[string]fakeAnswer{
		"conversations.history": okAnswer(historyBody(testThreadMsg)),
		"conversations.replies": okAnswer(repliesBody(testThreadMsg, testReplyMsg)),
	})
	col := collectFrom(t, fake, nil)
	var next map[string]chatCursor
	if err := json.Unmarshal(col.Cursors["chats"], &next); err != nil {
		t.Fatalf("cursors: %v", err)
	}
	if got := next["sl:C_1"].OldestTS; got != "1768464000.000100" {
		t.Fatalf("oldest_ts = %q, a reply must not move it", got)
	}
	want := []string{"sl:C_1:1768464000.000100", "sl:C_1:1768464100.000200"}
	if got := next["sl:C_1"].Seen; !slices.Equal(got, want) {
		t.Fatalf("seen = %v, want %v", got, want)
	}
}

func TestCollectWarnsWhenHistoryPagesRunOut(t *testing.T) {
	fake := singleChannelFake(nil, map[string]fakeAnswer{"conversations.history": messagePage("more", testDMMsg)})
	col := collectFrom(t, fake, nil)
	if got := fake.callCount("conversations.history"); got != maxHistoryPages {
		t.Fatalf("history calls = %d", got)
	}
	if !slices.Equal(col.Warnings, []string{truncationWarning("C_1", maxHistoryPages)}) {
		t.Fatalf("warnings = %v", col.Warnings)
	}
}

func TestCollectWarnsWhenReplyPagesRunOut(t *testing.T) {
	fake := singleChannelFake(nil, map[string]fakeAnswer{
		"conversations.history": okAnswer(historyBody(testThreadMsg)),
		"conversations.replies": messagePage("more", testReplyMsg),
	})
	col := collectFrom(t, fake, nil)
	if got := fake.callCount("conversations.replies"); got != maxReplyPages {
		t.Fatalf("replies calls = %d", got)
	}
	want := truncationWarning("C_1 thread 1768464000.000100", maxReplyPages)
	if !slices.Equal(col.Warnings, []string{want}) {
		t.Fatalf("warnings = %v", col.Warnings)
	}
}

func TestCollectKeepsTheCursorWhenALaterHistoryPageFails(t *testing.T) {
	fake := singleChannelFake(map[string][]fakeAnswer{
		"conversations.history": {
			messagePage("page2", testDMMsg),
			okAnswer(`{"ok":false,"error":"channel_not_found"}`),
			messagePage("", testDMMsg),
		},
	}, map[string]fakeAnswer{})
	fake.routes["users.conversations"] = okAnswer(`{"ok":true,"channels":[` +
		`{"id":"C_1","is_channel":true},{"id":"C_2","is_channel":true}]}`)
	cursors := core.ConnectorCursors{"chats": json.RawMessage(`{"sl:C_1":{"oldest_ts":"1768464000.000100"}}`)}
	col := collectFrom(t, fake, cursors)
	if len(col.Warnings) != 1 || !strings.HasPrefix(col.Warnings[0], "slack C_1:") {
		t.Fatalf("warnings = %v", col.Warnings)
	}
	var next map[string]chatCursor
	if err := json.Unmarshal(col.Cursors["chats"], &next); err != nil {
		t.Fatalf("cursors: %v", err)
	}
	if next["sl:C_1"].OldestTS != "1768464000.000100" || next["sl:C_2"].OldestTS != "1768464200.000300" {
		t.Fatalf("cursors = %+v", next)
	}
}

func TestReadChatReturnsMessagesAfterTheDate(t *testing.T) {
	routes := map[string]fakeAnswer{
		"auth.test":                         okAnswer(testOwnerUser),
		"conversations.info":                okAnswer(`{"ok":true,"channel":{"id":"D_1","is_im":true,"user":"U_ALEX"}}`),
		"conversations.history?channel=D_1": okAnswer(historyBody(testDMMsg, `{"ts":"1768464000.000100","user":"U_ALEX","text":"older"}`)),
		"users.info?user=U_ALEX":            okAnswer(testAlexUser),
	}
	c, err := openWithFake(t, "", &fakeSlack{routes: routes})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	msgs, err := c.ReadChat(context.Background(), core.ChatQuery{
		Ref:   "sl:D_1",
		After: "2026-01-15T08:00:00Z",
		Limit: 20,
	})
	if err != nil {
		t.Fatalf("ReadChat: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Ref != "sl:D_1:1768464200.000300" {
		t.Fatalf("ReadChat = %+v", msgs)
	}
}

func TestChatMembersResolveEveryMember(t *testing.T) {
	routes := map[string]fakeAnswer{
		"conversations.members":   okAnswer(`{"ok":true,"members":["U_ALEX","bad/id","U_OWNER"],"response_metadata":{"next_cursor":""}}`),
		"users.info?user=U_ALEX":  okAnswer(testAlexUser),
		"users.info?user=U_OWNER": okAnswer(testOwnerInfo),
	}
	c, err := openWithFake(t, "", &fakeSlack{routes: routes})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	members, err := c.ChatMembers(context.Background(), "sl:C_1")
	if err != nil {
		t.Fatalf("ChatMembers: %v", err)
	}
	if len(members) != 2 || members[0].MessagingID != "sl:U_ALEX" || members[1].MessagingID != "sl:U_OWNER" {
		t.Fatalf("members = %+v", members)
	}
	if _, err := c.ChatMembers(context.Background(), "mm:C_1"); err == nil {
		t.Fatal("a foreign reference is refused")
	}
}

func TestCursorRingStaysBoundedAndAdvances(t *testing.T) {
	prev := chatCursor{OldestTS: "1768464000.000100"}
	if next := advanceCursor(prev, nil, nil); next.OldestTS != prev.OldestTS || len(next.Seen) != 0 {
		t.Fatalf("an empty read must not move the cursor: %+v", next)
	}
	old := make([]string, 0, maxSeenPerChannel+5)
	for i := range maxSeenPerChannel + 5 {
		old = append(old, fmt.Sprintf("sl:C_1:1768463%03d.000100", i))
	}
	next := advanceCursor(chatCursor{OldestTS: prev.OldestTS, Seen: old}, nil, nil)
	if len(next.Seen) != maxSeenPerChannel || next.OldestTS != prev.OldestTS {
		t.Fatalf("unread refs beyond the ring are dropped: len=%d ts=%q", len(next.Seen), next.OldestTS)
	}
	advanced := advanceCursor(chatCursor{}, []slackMessage{{TS: "1768464999.000000"}}, nil)
	if advanced.OldestTS != "1768464999.000000" {
		t.Fatalf("cursor not advanced: ts=%q", advanced.OldestTS)
	}
}

func TestThreadsAreReadOnlyWhenTheyHaveNews(t *testing.T) {
	if !threadHasNew(slackMessage{LatestReply: testReplyTS}, testThreadTS) {
		t.Fatal("a reply newer than the cursor is news")
	}
	if threadHasNew(slackMessage{LatestReply: testThreadTS}, testReplyTS) {
		t.Fatal("a thread whose latest reply is older than the cursor is not read")
	}
	if !threadHasNew(slackMessage{}, testThreadTS) {
		t.Fatal("a thread without a latest reply is read")
	}
}
