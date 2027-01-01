package slack

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const (
	watchedCursor = "1768464000.000100"
	laterReply    = `{"ts":"1768470000.000100","thread_ts":"1768464000.000100","user":"U_ALEX","text":"later"}`
)

func watchedParent() string {
	return `{"ts":"1768464000.000100","user":"U_ALEX","text":"q","reply_count":1,"latest_reply":"1768470000.000100"}`
}

func chatCursors(t *testing.T, col core.Collection) map[string]chatCursor {
	t.Helper()
	var next map[string]chatCursor
	if err := json.Unmarshal(col.Cursors["chats"], &next); err != nil {
		t.Fatalf("cursors: %v", err)
	}
	return next
}

func TestCollectReadsALaterReplyToACollectedMessage(t *testing.T) {
	fake := singleChannelFake(nil, map[string]fakeAnswer{
		"conversations.history": okAnswer(historyBody(watchedParent())),
		"conversations.replies": okAnswer(repliesBody(watchedParent(), laterReply)),
	})
	stored := core.ConnectorCursors{"chats": json.RawMessage(`{"sl:C_1":{"oldest_ts":"` + watchedCursor + `"}}`)}
	col := collectFrom(t, fake, stored)
	if len(col.Messages) != 1 || col.Messages[0].Body != "later" || col.Messages[0].ReplyToRef != "sl:C_1:"+watchedCursor {
		t.Fatalf("messages = %+v", col.Messages)
	}
	if got := fake.queries["conversations.history"][0].Get("oldest"); compareTS(got, watchedCursor) >= 0 {
		t.Fatalf("the parent is listed again only if the history starts before it: oldest=%q", got)
	}
	next := chatCursors(t, col)["sl:C_1"]
	if next.OldestTS != watchedCursor || next.ThreadsTS != "1768470000.000100" {
		t.Fatalf("cursor = %+v", next)
	}
	col = collectFrom(t, fake, col.Cursors)
	if len(col.Messages) != 0 || fake.callCount("conversations.replies") != 1 || fake.callCount("conversations.history") != 2 {
		t.Fatalf("a quiet pass reads no thread: messages=%+v calls=%v", col.Messages, fake.calls)
	}
}

func TestCollectKeepsTheThreadMarkWhenAThreadFails(t *testing.T) {
	fake := singleChannelFake(nil, map[string]fakeAnswer{
		"conversations.history": okAnswer(historyBody(watchedParent())),
		"conversations.replies": okAnswer(`{"ok":false,"error":"thread_not_found"}`),
	})
	stored := core.ConnectorCursors{"chats": json.RawMessage(`{"sl:C_1":{"oldest_ts":"` + watchedCursor + `"}}`)}
	if got := chatCursors(t, collectFrom(t, fake, stored))["sl:C_1"].ThreadsTS; got != watchedCursor {
		t.Fatalf("thread mark = %q", got)
	}
}

func TestCollectReadsABusyChannelFromItsCursor(t *testing.T) {
	window := `{"ok":true,"messages":[{"ts":"1768300000.000100","user":"U_ALEX","text":"a"},` +
		`{"ts":"1768300001.000100","user":"U_ALEX","text":"b"}],"has_more":true}`
	fake := singleChannelFake(map[string][]fakeAnswer{
		"conversations.history": {okAnswer(window), okAnswer(historyBody(testDMMsg))},
	}, map[string]fakeAnswer{})
	stored := core.ConnectorCursors{"chats": json.RawMessage(`{"sl:C_1":{"oldest_ts":"` + watchedCursor + `"}}`)}
	col := collectFrom(t, fake, stored)
	if len(col.Messages) != 1 || col.Messages[0].Body != "hello" {
		t.Fatalf("messages = %+v", col.Messages)
	}
	history := fake.queries["conversations.history"]
	if len(history) != 2 || history[1].Get("oldest") != watchedCursor {
		t.Fatalf("history = %v", history)
	}
}

func TestReachesBackNeedsANewestFirstPage(t *testing.T) {
	newestFirst := []slackMessage{{TS: "30.1"}, {TS: "10.1"}}
	if !reachesBack(newestFirst, "20.1") || reachesBack(newestFirst, "5.1") {
		t.Fatal("a newest-first page reaches back to its oldest message")
	}
	if reachesBack([]slackMessage{{TS: "10.1"}, {TS: "30.1"}}, "20.1") {
		t.Fatal("an oldest-first page proves nothing")
	}
}

func TestRenderTextReadsMarksAndKeepsTypedOnes(t *testing.T) {
	people := map[string]core.SourcePerson{"U_ALEX": {Name: "Alex Test"}}
	cases := map[string]string{
		"<@U_ALEX> ok?":                        "@Alex Test ok?",
		"<@U_NONE>":                            "@U_NONE",
		"&lt;@U_ALEX&gt; &amp;lt;":             "<@U_ALEX> &lt;",
		"<!channel> <!here> <!everyone>":       "@channel @here @everyone",
		"<!subteam^S1|@devs>":                  "@devs",
		"<#C_1|project>":                       "#project",
		"<https://example.org/a?b=1&amp;c=2>":  "https://example.org/a?b=1&c=2",
		"<https://example.org|the page>":       "the page (https://example.org)",
		"<mailto:a@example.org|a@example.org>": "a@example.org",
		"a < b :tada:":                         "a < b :tada:",
	}
	for raw, want := range cases {
		if got := renderText(raw, people, nil); got != want {
			t.Errorf("renderText(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := mentionedIDs([]slackMessage{{Text: "<@U_1> <@U_2|b> &lt;@U_3&gt;"}}); !slices.Equal(got, []string{"U_1", "U_2"}) {
		t.Fatalf("mentioned = %v", got)
	}
}

func TestHistoryGivesNoContactToSlackOrTheOwner(t *testing.T) {
	routes := map[string]fakeAnswer{
		"auth.test": okAnswer(testOwnerUser),
		"users.conversations": okAnswer(`{"ok":true,"channels":[` +
			`{"id":"D_1","is_im":true,"user":"USLACKBOT"},{"id":"D_2","is_im":true,"user":"U_OWNER"},` +
			`{"id":"D_3","is_im":true,"user":"USLACK"},{"id":"D_4","is_im":true,"user":"U_ALEX"}]}`),
		"users.info?user=U_ALEX": okAnswer(testAlexUser),
		"users.info":             okAnswer(`{"ok":false,"error":"user_not_found"}`),
	}
	c, err := openWithFake(t, "", &fakeSlack{routes: routes})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	chats, _, err := c.ListHistoryChats(context.Background())
	if err != nil || len(chats) != 4 {
		t.Fatalf("chats=%d err=%v", len(chats), err)
	}
	var members []string
	for _, chat := range chats {
		for _, member := range chat.Channel.Members {
			members = append(members, member.MessagingID)
		}
	}
	if !slices.Equal(members, []string{"sl:U_ALEX"}) {
		t.Fatalf("members = %v", members)
	}
}
