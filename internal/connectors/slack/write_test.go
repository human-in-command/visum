package slack

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const (
	testChannelTarget = "sl:C_1"
	testThreadTarget  = "sl:C_1:1768464000.000100"
	testPostedJSON    = `{"ok":true,"channel":"C_1","ts":"1768464200.000400"}`
)

func authorizeMessage(t *testing.T, target string) core.WriteAuthorization {
	t.Helper()
	auth, err := contracttest.Authorize(core.PreflightActionMessage, target)
	if err != nil {
		t.Fatalf("authorize %s: %v", target, err)
	}
	return auth
}

func postWith(answer fakeAnswer) *fakeSlack {
	return &fakeSlack{routes: map[string]fakeAnswer{"chat.postMessage": answer}}
}

func TestWriteGuardsRefuseBeforeAnyCall(t *testing.T) {
	ctx := context.Background()
	auth := authorizeMessage(t, testChannelTarget)
	message := core.ChatMessageWrite{ChatRef: testChannelTarget, Body: "Hello"}

	for _, mode := range []string{"", "brouillon"} {
		fake := postWith(okAnswer(testPostedJSON))
		c, err := openWithFake(t, mode, fake)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if _, err := c.SendChat(ctx, auth, message); ce(t, err).Code != core.CodeExternal {
			t.Fatalf("mode %q: sending must be refused", mode)
		}
		if len(fake.calls) != 0 {
			t.Fatalf("mode %q: a closed send makes no call, got %v", mode, fake.calls)
		}
	}

	fake := postWith(okAnswer(testPostedJSON))
	c, err := openWithFake(t, "direct", fake)
	if err != nil {
		t.Fatalf("open direct: %v", err)
	}
	refusals := map[string]core.ChatMessageWrite{
		"html":     {ChatRef: testChannelTarget, Body: "Hello", HTML: true},
		"images":   {ChatRef: testChannelTarget, Body: "Hello", Images: []core.OutgoingFile{{Name: "a.png", Content: []byte("x")}}},
		"empty":    {ChatRef: testChannelTarget, Body: "   "},
		"oversize": {ChatRef: testChannelTarget, Body: strings.Repeat("x", MaxTextRunes+1)},
		"bad ref":  {ChatRef: "sl:C_1:not-a-ts", Body: "Hello"},
		"foreign":  {ChatRef: "mm:C_1", Body: "Hello"},
	}
	for name, msg := range refusals {
		if _, err := c.SendChat(ctx, authorizeMessage(t, msg.ChatRef), msg); err == nil {
			t.Fatalf("%s: must be refused", name)
		}
	}
	if len(fake.calls) != 0 {
		t.Fatalf("refused writes make no call, got %v", fake.calls)
	}
	if _, err := c.SendChat(ctx, core.WriteAuthorization{}, message); err == nil {
		t.Fatal("a write without authorization is refused")
	}
	if _, err := c.SendChat(ctx, authorizeMessage(t, "sl:C_9"), message); err == nil {
		t.Fatal("an authorization for another target is refused")
	}
	if len(fake.calls) != 0 {
		t.Fatalf("unauthorized writes make no call, got %v", fake.calls)
	}
}

func ce(t *testing.T, err error) *core.ConnectorError {
	t.Helper()
	return connectorError(t, err)
}

func TestSendChatPostsOnceAndReturnsTheReference(t *testing.T) {
	fake := postWith(okAnswer(testPostedJSON))
	c, err := openWithFake(t, "direct", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	receipt, err := c.SendChat(context.Background(), authorizeMessage(t, testThreadTarget), core.ChatMessageWrite{
		ChatRef: testThreadTarget,
		Body:    "Thread reply",
	})
	if err != nil {
		t.Fatalf("SendChat: %v", err)
	}
	if receipt.MessageRef != "sl:C_1:1768464200.000400" || receipt.Status != http.StatusOK {
		t.Fatalf("receipt = %+v", receipt)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("a send is posted once, calls=%v", fake.calls)
	}
	var sent map[string]string
	if err := json.Unmarshal(fake.lastBody, &sent); err != nil {
		t.Fatalf("body: %v", err)
	}
	if sent["channel"] != "C_1" || sent["text"] != "Thread reply" || sent["thread_ts"] != "1768464000.000100" {
		t.Fatalf("sent body = %v", sent)
	}
}

func TestSendChatEscapesMrkdwnControlCharacters(t *testing.T) {
	fake := postWith(okAnswer(testPostedJSON))
	c, err := openWithFake(t, "direct", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := c.SendChat(context.Background(), authorizeMessage(t, testChannelTarget), core.ChatMessageWrite{
		ChatRef: testChannelTarget, Body: "A & B <!channel> <https://example.com|label> &lt;",
	}); err != nil {
		t.Fatalf("SendChat: %v", err)
	}
	var sent map[string]string
	if err := json.Unmarshal(fake.lastBody, &sent); err != nil {
		t.Fatalf("body: %v", err)
	}
	want := "A &amp; B &lt;!channel&gt; &lt;https://example.com|label&gt; &amp;lt;"
	if sent["text"] != want {
		t.Fatalf("text = %q, want %q", sent["text"], want)
	}
}

func TestSendChatRefusesTextTooLongOnceEscaped(t *testing.T) {
	fake := postWith(okAnswer(testPostedJSON))
	c, err := openWithFake(t, "direct", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	body := strings.Repeat("&", MaxTextRunes/len("&amp;")+1)
	if _, err := c.SendChat(context.Background(), authorizeMessage(t, testChannelTarget), core.ChatMessageWrite{
		ChatRef: testChannelTarget, Body: body,
	}); err == nil {
		t.Fatal("an escaped text over the limit is refused")
	}
	if len(fake.calls) != 0 {
		t.Fatalf("a refused write makes no call, got %v", fake.calls)
	}
}

func TestSendChatChannelOmitsThreadTS(t *testing.T) {
	fake := postWith(okAnswer(testPostedJSON))
	c, err := openWithFake(t, "direct", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := c.SendChat(context.Background(), authorizeMessage(t, testChannelTarget), core.ChatMessageWrite{
		ChatRef: testChannelTarget, Body: "Hello",
	}); err != nil {
		t.Fatalf("SendChat: %v", err)
	}
	if strings.Contains(string(fake.lastBody), "thread_ts") {
		t.Fatalf("a channel post carries no thread_ts: %s", fake.lastBody)
	}
}

func TestSendChatLogicalRefusalIsCertain(t *testing.T) {
	cases := map[string]core.ConnectorError{
		"channel_not_found": {Code: core.CodeExternal},
		"not_in_channel":    {Code: core.CodeExternal},
		"invalid_auth":      {Code: core.CodeAuthRequired},
	}
	for code, want := range cases {
		fake := postWith(okAnswer(`{"ok":false,"error":"` + code + `"}`))
		c, err := openWithFake(t, "direct", fake)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		_, err = c.SendChat(context.Background(), authorizeMessage(t, testChannelTarget), core.ChatMessageWrite{
			ChatRef: testChannelTarget, Body: "Hello",
		})
		got := ce(t, err)
		if got.Code != want.Code {
			t.Fatalf("%s: code = %q, want %q", code, got.Code, want.Code)
		}
		if core.WriteMayHaveLeft(err) {
			t.Fatalf("%s: a logical refusal is certain, nothing left", code)
		}
		if !strings.Contains(got.Reason, code) {
			t.Fatalf("%s: the reason should name the code, got %q", code, got.Reason)
		}
	}
}

func TestSendChatUncertainOutcomesAreNeverReplayed(t *testing.T) {
	cases := map[string]struct {
		answer fakeAnswer
		code   string
		leaked bool
	}{
		"server error":     {fakeAnswer{status: http.StatusInternalServerError, body: "oops"}, core.CodeWriteUncertain, true},
		"unreadable ok":    {okAnswer(`{"ok":true}`), core.CodeWriteUncertain, true},
		"empty ok answer":  {okAnswer(`{"ok":false}`), core.CodeWriteUncertain, true},
		"bad json":         {okAnswer(`not json`), core.CodeWriteUncertain, true},
		"rate limited":     {fakeAnswer{status: http.StatusTooManyRequests, body: `{"ok":false,"error":"ratelimited"}`}, core.CodeRateLimited, false},
		"client refusal":   {fakeAnswer{status: http.StatusBadRequest, body: `{"ok":false,"error":"msg_too_long"}`}, core.CodeExternal, false},
		"forbidden status": {fakeAnswer{status: http.StatusForbidden, body: `{"ok":false}`}, core.CodeAuthRequired, false},
	}
	for name, tc := range cases {
		fake := postWith(tc.answer)
		c, err := openWithFake(t, "direct", fake)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		_, err = c.SendChat(context.Background(), authorizeMessage(t, testChannelTarget), core.ChatMessageWrite{
			ChatRef: testChannelTarget, Body: "Hello",
		})
		if got := ce(t, err).Code; got != tc.code {
			t.Fatalf("%s: code = %q, want %q", name, got, tc.code)
		}
		if core.WriteMayHaveLeft(err) != tc.leaked {
			t.Fatalf("%s: WriteMayHaveLeft = %v, want %v", name, core.WriteMayHaveLeft(err), tc.leaked)
		}
		if len(fake.calls) != 1 {
			t.Fatalf("%s: a write is sent once, calls=%v", name, fake.calls)
		}
	}
}

func TestSendOwnerMailIsAuthorizedAndUnsupported(t *testing.T) {
	c, err := openWithFake(t, "direct", &fakeSlack{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ctx := context.Background()
	if _, err := c.SendOwnerMail(ctx, core.WriteAuthorization{}, core.OwnerMailWrite{}); err == nil {
		t.Fatal("an unauthorized mail is refused")
	}
	authMail, err := contracttest.Authorize(core.PreflightActionMail, core.WriteOwnerMailRef)
	if err != nil {
		t.Fatalf("authorize mail: %v", err)
	}
	_, err = c.SendOwnerMail(ctx, authMail, core.OwnerMailWrite{Subject: "s", Text: "b"})
	if ce(t, err).Code != core.CodeExternal {
		t.Fatal("a mail is not supported by Slack")
	}
}

func TestPlannedCallsDescribeTheSend(t *testing.T) {
	c, err := openWithFake(t, "", &fakeSlack{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	thread, ok := c.PlannedCalls(core.ChatTarget{Ref: testThreadTarget})
	if !ok || len(thread.List) != 1 {
		t.Fatalf("thread preview: ok=%v val=%+v", ok, thread)
	}
	channel, ok := c.PlannedCalls(core.ChatTarget{User: testChannelTarget})
	if !ok || len(channel.List) != 1 {
		t.Fatalf("channel preview through User: ok=%v val=%+v", ok, channel)
	}
	if _, ok := c.PlannedCalls(core.ChatTarget{Ref: "mm:C_1"}); ok {
		t.Fatal("a foreign target has no planned call")
	}
}
