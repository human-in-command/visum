package slack

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

type fakeChannel struct {
	history []slackMessage
	threads map[string][]slackMessage
}

func (ch *fakeChannel) serve(method string, query url.Values) (fakeAnswer, bool) {
	source := ch.history
	switch method {
	case conversationsHistoryMethod:
	case conversationsRepliesMethod:
		source = ch.threads[query.Get("ts")]
	default:
		return fakeAnswer{}, false
	}
	oldest, latest := query.Get("oldest"), query.Get("latest")
	var window []slackMessage
	for _, msg := range source {
		if (oldest == "" || compareTS(msg.TS, oldest) > 0) && (latest == "" || compareTS(msg.TS, latest) <= 0) {
			window = append(window, msg)
		}
	}
	forward := method == conversationsRepliesMethod || (oldest != "" && latest == "")
	slices.SortFunc(window, func(a, b slackMessage) int {
		if forward {
			return compareTS(a.TS, b.TS)
		}
		return compareTS(b.TS, a.TS)
	})
	limit, _ := strconv.Atoi(query.Get("limit"))
	offset, _ := strconv.Atoi(query.Get("cursor"))
	page := slices.Clone(window[offset:min(offset+limit, len(window))])
	slices.SortFunc(page, func(a, b slackMessage) int { return compareTS(b.TS, a.TS) })
	reply := map[string]any{"ok": true, "messages": page, "has_more": offset+limit < len(window)}
	if offset+limit < len(window) {
		reply["response_metadata"] = map[string]string{"next_cursor": strconv.Itoa(offset + limit)}
	}
	body, _ := json.Marshal(reply)
	return okAnswer(string(body)), true
}

var testNow = contracttest.Now.Unix()

func at(offset int64) string { return strconv.FormatInt(testNow+offset, 10) + ".000100" }

func said(offset int64, text string) slackMessage {
	return slackMessage{TS: at(offset), User: "U_ALEX", Text: text}
}

func run(first, count int64, text string) []slackMessage {
	out := make([]slackMessage, 0, count)
	for i := range count {
		out = append(out, said(first+i, fmt.Sprintf("%s %d", text, i)))
	}
	return out
}

func since(ts string) core.ConnectorCursors {
	return core.ConnectorCursors{"chats": json.RawMessage(`{"sl:C_1":{"oldest_ts":"` + ts + `"}}`)}
}

type movableClock struct{ now time.Time }

func (c *movableClock) Now() time.Time { return c.now }

func openOnChannel(t *testing.T, channel *fakeChannel) (*Connector, *movableClock) {
	t.Helper()
	fake := singleChannelFake(nil, map[string]fakeAnswer{
		"auth.test":          okAnswer(testOwnerUser),
		"conversations.info": okAnswer(`{"ok":true,"channel":{"id":"C_1","is_channel":true}}`),
	})
	fake.serve = channel.serve
	c, err := openWithFake(t, "", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	clock := &movableClock{now: contracttest.Now}
	c.env.Clock = clock
	return c, clock
}

func pass(t *testing.T, c *Connector, cursors core.ConnectorCursors) (core.Collection, []string) {
	t.Helper()
	col, err := c.Collect(context.Background(), core.CollectRequest{Cursors: cursors})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	return col, bodies(col.Messages)
}

func bodies(messages []core.SourceMessage) []string {
	var out []string
	for _, msg := range messages {
		out = append(out, msg.Body)
	}
	return out
}

func TestCollectSeesNewMessagesBehindAFullPage(t *testing.T) {
	channel := &fakeChannel{history: append(run(-1000, 150, "old"), run(-100, 9, "new")...)}
	c, _ := openOnChannel(t, channel)
	col, got := pass(t, c, since(at(-500)))
	if len(got) != 9 || got[0] != "new 0" || got[8] != "new 8" {
		t.Fatalf("messages = %q", got)
	}
	if _, again := pass(t, c, col.Cursors); len(again) != 0 {
		t.Fatalf("second pass = %q", again)
	}
}

func TestReadChatKeepsTheNewestMessagesAfterTheDate(t *testing.T) {
	c, _ := openOnChannel(t, &fakeChannel{history: run(-100, 20, "m")})
	after := core.ToUTCISO(time.Unix(testNow-200, 0).UTC())
	got, err := c.ReadChat(context.Background(), core.ChatQuery{Ref: "sl:C_1", After: after, Limit: 5})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if want := []string{"m 15", "m 16", "m 17", "m 18", "m 19"}; !slices.Equal(bodies(got), want) {
		t.Fatalf("messages = %q", bodies(got))
	}
}

func TestCollectLosesNothingWhenTheClockIsLaterThanTheMargin(t *testing.T) {
	const day = 24 * 60 * 60
	answered := said(-100, "answered")
	answered.ReplyCount, answered.LatestReply = 1, at(2*day+20)
	ahead := said(2*day, "ahead")
	ahead.ReplyCount, ahead.LatestReply = 1, at(2*day+10)
	reply := func(parent slackMessage, offset int64, text string) []slackMessage {
		msg := said(offset, text)
		msg.ThreadTS = parent.TS
		return []slackMessage{parent, msg}
	}
	channel := &fakeChannel{
		history: []slackMessage{answered, ahead},
		threads: map[string][]slackMessage{
			answered.TS: reply(answered, 2*day+20, "late reply"),
			ahead.TS:    reply(ahead, 2*day+10, "reply to ahead"),
		},
	}
	c, clock := openOnChannel(t, channel)
	col, first := pass(t, c, since(at(-200)))
	clock.now = clock.now.Add(3 * day * time.Second)
	_, second := pass(t, c, col.Cursors)
	got := strings.Join(append(first, second...), ",")
	for _, want := range []string{"answered", "late reply", "ahead", "reply to ahead"} {
		if strings.Count(","+got+",", ","+want+",") != 1 {
			t.Fatalf("%q read other than once: %q", want, got)
		}
	}
}

func TestTruncatedPassKeepsTheRepliesOfUnreadParents(t *testing.T) {
	channel := &fakeChannel{history: run(-700, 650, "m"), threads: map[string][]slackMessage{}}
	answer := func(index int, offset int64, text string) {
		parent := &channel.history[index]
		parent.ReplyCount, parent.LatestReply = 1, at(offset)
		msg := said(offset, text)
		msg.ThreadTS = parent.TS
		channel.threads[parent.TS] = []slackMessage{*parent, msg}
	}
	answer(520, -40, "reply in the gap")
	answer(649, -10, "reply on the newest")
	c, _ := openOnChannel(t, channel)
	col, first := pass(t, c, since(at(-800)))
	_, second := pass(t, c, col.Cursors)
	if !slices.Contains(append(first, second...), "reply in the gap") {
		t.Fatal("the reply to an unread parent was lost")
	}
}

func TestCollectNamesAChannelSlackSendsWithoutLabel(t *testing.T) {
	channel := &fakeChannel{history: []slackMessage{said(-10, "see <#C_2> and <#C_9>")}}
	fake := singleChannelFake(nil, map[string]fakeAnswer{"auth.test": okAnswer(testOwnerUser)})
	fake.serve = channel.serve
	fake.routes["users.conversations"] = okAnswer(`{"ok":true,"channels":[` +
		`{"id":"C_1","name":"project","is_channel":true},{"id":"C_2","name":"random","is_channel":true}]}`)
	c, err := openWithFake(t, "", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_, got := pass(t, c, since(at(-100)))
	if len(got) == 0 || got[0] != "see #random and #C_9" {
		t.Fatalf("messages = %q", got)
	}
}
