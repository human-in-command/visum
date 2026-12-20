package gmessages

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func TestGMessagesWriteContract(t *testing.T) {
	contracttest.Run(t, contracttest.Suite{
		Name:           Name,
		Factory:        Open,
		Settings:       baseSettings(),
		SecretSettings: []string{"GMESSAGES_TOKEN"},
		Writes: []contracttest.WriteCase{
			{
				Name:      "send chat",
				Action:    core.PreflightActionMessage,
				TargetRef: "gm:" + testNadiaConv,
				Tape:      contracttest.LoadExchanges(t, recorded, "testdata/send_chat.json"),
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorWrite).SendChat(ctx, auth, core.ChatMessageWrite{
						ChatRef: "gm:" + testNadiaConv, Body: "Hello there",
					})
				},
				Check: func(t *testing.T, receipt any) {
					got := receipt.(core.WriteReceipt)
					if got.MessageRef != "gm:msg-ok-1" || got.Status != http.StatusOK {
						t.Fatalf("unexpected SendChat receipt: %+v", got)
					}
				},
			},
			{
				Name:      "open chat",
				Action:    core.PreflightActionMessage,
				TargetRef: "chat-nouveau:7",
				Tape:      contracttest.LoadExchanges(t, recorded, "testdata/open_chat.json"),
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorChatOpener).OpenChat(ctx, auth, core.NewChatWrite{
						TargetRef:  "chat-nouveau:7",
						Recipients: []core.ChatTarget{{Name: "Nadia Essai", Phone: testNadiaTel, By: "telephone"}},
						Body:       "First hello",
					})
				},
				Check: func(t *testing.T, receipt any) {
					got := receipt.(core.NewChatReceipt)
					if got.ChatRef != "gm:"+testNadiaConv || got.MessageRef != "gm:msg-open-1" || len(got.Members) != 2 ||
						got.Members[1].Phone != testNadiaTel || got.Members[1].Name != "Nadia Essai" {
						t.Fatalf("unexpected OpenChat receipt: %+v", got)
					}
				},
			},
		},
	})
}

type sendReply struct {
	status int
	body   string
	header http.Header
}

type sendBridge struct {
	calls   int
	request *http.Request
	body    string
	reply   sendReply
}

func (s *sendBridge) RoundTrip(req *http.Request) (*http.Response, error) {
	s.calls++
	s.request = req
	if req.Body != nil {
		raw, _ := io.ReadAll(req.Body)
		s.body = string(raw)
	}
	return textResponse(s.reply.status, s.reply.body, s.reply.header), nil
}

func jsonReply(status int, payload any) sendReply {
	raw, _ := json.Marshal(payload)
	return sendReply{status: status, body: string(raw), header: http.Header{"Content-Type": {"application/json"}}}
}

func sent(status int, results map[string]any) sendReply {
	return jsonReply(status, map[string]any{"ok": true, "results": results})
}

func authorize(t *testing.T, ref string) core.WriteAuthorization {
	t.Helper()
	auth, err := contracttest.Authorize(core.PreflightActionMessage, ref)
	if err != nil {
		t.Fatal(err)
	}
	return auth
}

func TestSendIsOneRequestWithItsIdempotencyKeyAndNeverReplayed(t *testing.T) {
	ctx := context.Background()
	ref := "gm:" + testNadiaConv
	auth := authorize(t, ref)

	bridge := &sendBridge{reply: sent(200, map[string]any{"conversation_id": testNadiaConv, "message_id": "msg-ok-1"})}
	conn, err := openWithTransport(t, baseSettings(), bridge, nil)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := conn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "SecretBodyContent"})
	if err != nil || receipt.MessageRef != "gm:msg-ok-1" || bridge.calls != 1 {
		t.Fatalf("SendChat: %+v %v calls=%d", receipt, err, bridge.calls)
	}
	req := bridge.request
	if req.Method != http.MethodPost || req.URL.EscapedPath() != "/send" ||
		req.Header.Get("Idempotency-Key") != wire.IdempotencyKey(auth.PreflightID(), ref, true) ||
		req.Header.Get("Authorization") != "Bearer "+testSecretTok || req.Header.Get("Accept") != "application/json" {
		t.Fatalf("unexpected request: %s %s %v", req.Method, req.URL, req.Header)
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(bridge.body), &payload); err != nil ||
		payload["conversation_id"] != testNadiaConv || payload["text"] != "SecretBodyContent" || len(payload) != 2 {
		t.Fatalf("unexpected payload: %q %v", bridge.body, err)
	}

	// Anything that leaves the write unknown is uncertain, the conversation the bridge named is kept, and nothing is
	// sent twice.
	uncertain := map[string]sendReply{
		"202 accepted":        sent(202, map[string]any{"conversation_id": testNadiaConv, "message_id": nil, "pending": true}),
		"pending status":      sent(200, map[string]any{"conversation_id": testNadiaConv, "message_id": "msg-x", "status": "Pending"}),
		"pending flag":        sent(200, map[string]any{"conversation_id": testNadiaConv, "message_id": "msg-x", "pending": true}),
		"no message id":       sent(200, map[string]any{"conversation_id": testNadiaConv, "status": "sent"}),
		"blank message id":    sent(200, map[string]any{"conversation_id": testNadiaConv, "message_id": "  "}),
		"unreadable answer":   {status: 200, body: "<html>"},
		"empty answer":        {status: 200},
		"answer without data": jsonReply(200, map[string]any{"ok": true}),
		"server error":        jsonReply(500, map[string]any{"ok": false}),
		"gateway timeout":     jsonReply(504, map[string]any{"ok": false}),
	}
	for name, reply := range uncertain {
		bridge := &sendBridge{reply: reply}
		conn, _ := openWithTransport(t, baseSettings(), bridge, nil)
		_, err := conn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "Ping"})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeWriteUncertain || !core.WriteMayHaveLeft(err) || bridge.calls != 1 {
			t.Fatalf("%s: expected one uncertain send, got %v (calls=%d)", name, err, bridge.calls)
		}
		if strings.Contains(err.Error(), "Ping") || strings.Contains(err.Error(), testSecretTok) {
			t.Fatalf("%s: the error shows content or a secret: %v", name, err)
		}
		if name == "202 accepted" && ce.Leftover.ChatRef != "gm:"+testNadiaConv {
			t.Fatalf("the conversation the bridge named is kept: %+v", ce.Leftover)
		}
	}

	// A refusal of the bridge is certain: nothing left, and the codes tell why.
	for status, want := range map[int]string{400: core.CodeExternal, 401: core.CodeAuthRequired, 404: core.CodeExternal, 429: core.CodeRateLimited} {
		bridge := &sendBridge{reply: jsonReply(status, map[string]any{"ok": false, "error": map[string]any{"code": "x", "certain": true}})}
		conn, _ := openWithTransport(t, baseSettings(), bridge, nil)
		_, err := conn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "Ping"})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != want || core.WriteMayHaveLeft(err) || bridge.calls != 1 {
			t.Fatalf("%d: expected a certain %s failure, got %v (calls=%d)", status, want, err, bridge.calls)
		}
	}
}

func TestSendRefusalsMakeNoCall(t *testing.T) {
	ctx := context.Background()
	ref := "gm:" + testNadiaConv
	auth := authorize(t, ref)
	bridge := &sendBridge{reply: sent(200, map[string]any{"message_id": "msg-1"})}
	conn, _ := openWithTransport(t, baseSettings(), bridge, nil)

	// Draft mode (ENVOI is not direct) is a certain refusal.
	draft := baseSettings()
	draft["ENVOI"] = "brouillon"
	draftBridge := &sendBridge{reply: sent(200, map[string]any{"message_id": "msg-1"})}
	draftConn, _ := openWithTransport(t, draft, draftBridge, nil)
	if _, err := draftConn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "Hi"}); err == nil ||
		core.WriteMayHaveLeft(err) || draftBridge.calls != 0 {
		t.Fatalf("draft mode: err=%v calls=%d", err, draftBridge.calls)
	}

	// An authorization for another target never sends.
	other := authorize(t, "gm:conv-other")
	if _, err := conn.SendChat(ctx, other, core.ChatMessageWrite{ChatRef: ref, Body: "Hi"}); err == nil || bridge.calls != 0 {
		t.Fatalf("an authorization of another target: err=%v calls=%d", err, bridge.calls)
	}

	tooLong := strings.Repeat("Z", MaxTextRunes+1)
	cases := map[string]core.ChatMessageWrite{
		"empty body":   {ChatRef: ref, Body: "  \n"},
		"too long":     {ChatRef: ref, Body: tooLong},
		"html":         {ChatRef: ref, Body: "<b>hi</b>", HTML: true},
		"image":        {ChatRef: ref, Body: "img", Images: []core.OutgoingFile{{Name: "a.png"}}},
		"phone as ref": {ChatRef: "gm:" + testNadiaTel, Body: "Hi"},
		"traversal":    {ChatRef: "gm:../x", Body: "Hi"},
		"slash":        {ChatRef: "gm:a/b", Body: "Hi"},
		"query":        {ChatRef: "gm:a?x=1", Body: "Hi"},
	}
	for name, message := range cases {
		auth := authorize(t, message.ChatRef)
		_, err := conn.SendChat(ctx, auth, message)
		if err == nil || bridge.calls != 0 || strings.Contains(err.Error(), "ZZZZ") {
			t.Fatalf("%s: expected a refusal without a call, got %v (calls=%d)", name, err, bridge.calls)
		}
	}

	mail, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteOwnerMailRef)
	if _, err := conn.SendOwnerMail(ctx, mail, core.OwnerMailWrite{Subject: "S", Text: "B"}); err == nil || bridge.calls != 0 {
		t.Fatalf("owner mail is refused: %v calls=%d", err, bridge.calls)
	}
	if _, err := conn.SendOwnerMail(ctx, auth, core.OwnerMailWrite{Subject: "S", Text: "B"}); err == nil || bridge.calls != 0 {
		t.Fatalf("an authorization for a message cannot send a mail: %v calls=%d", err, bridge.calls)
	}
}

func TestOpenChatSendsOnePhoneMessage(t *testing.T) {
	ctx := context.Background()
	target := "chat-nouveau:7"
	auth := authorize(t, target)
	bridge := &sendBridge{reply: sent(200, map[string]any{"conversation_id": "conv-new", "message_id": "msg-open-1"})}
	conn, _ := openWithTransport(t, baseSettings(), bridge, mapConfig{"general.default_country_code": "33"})

	receipt, err := conn.OpenChat(ctx, auth, core.NewChatWrite{
		TargetRef: target, Body: "Hello",
		Recipients: []core.ChatTarget{{Ref: "gm:06 39 98 00 02", By: "telephone"}},
	})
	if err != nil || bridge.calls != 1 {
		t.Fatalf("OpenChat: %v calls=%d", err, bridge.calls)
	}
	if receipt.ChatRef != "gm:conv-new" || receipt.MessageRef != "gm:msg-open-1" || len(receipt.Members) != 2 ||
		receipt.Members[0].Phone != testOwnerTel || receipt.Members[1].Phone != testNadiaTel {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(bridge.body), &payload); err != nil || payload["phone"] != testNadiaTel ||
		payload["text"] != "Hello" || len(payload) != 2 {
		t.Fatalf("a national number is sent as E.164 with the default country code: %q %v", bridge.body, err)
	}

	// Without a conversation id in the answer, the channel is the phone pseudo reference, as the Python adapter did.
	bridge = &sendBridge{reply: sent(200, map[string]any{"message_id": "msg-open-2"})}
	conn, _ = openWithTransport(t, baseSettings(), bridge, nil)
	receipt, err = conn.OpenChat(ctx, auth, core.NewChatWrite{
		TargetRef: target, Body: "Hello", Recipients: []core.ChatTarget{{Phone: testNadiaTel}},
	})
	if err != nil || receipt.ChatRef != "gm:"+testNadiaTel {
		t.Fatalf("pseudo channel: %+v %v", receipt, err)
	}

	// A group, a topic, HTML, an image, no number and a conversation reference instead of a number are refused.
	for name, chat := range map[string]core.NewChatWrite{
		"group":      {TargetRef: target, Body: "Hi", Recipients: []core.ChatTarget{{Phone: testNadiaTel}, {Phone: testClaireTel}}},
		"topic":      {TargetRef: target, Body: "Hi", Topic: "Team", Recipients: []core.ChatTarget{{Phone: testNadiaTel}}},
		"html":       {TargetRef: target, Body: "Hi", HTML: true, Recipients: []core.ChatTarget{{Phone: testNadiaTel}}},
		"nobody":     {TargetRef: target, Body: "Hi"},
		"no number":  {TargetRef: target, Body: "Hi", Recipients: []core.ChatTarget{{Name: "Nadia"}}},
		"not number": {TargetRef: target, Body: "Hi", Recipients: []core.ChatTarget{{Ref: "gm:" + testNadiaConv}}},
	} {
		before := bridge.calls
		if _, err := conn.OpenChat(ctx, auth, chat); err == nil || bridge.calls != before {
			t.Fatalf("%s: expected a refusal without a call, got %v", name, err)
		}
	}
}

func TestSendNeverCallsAnotherHost(t *testing.T) {
	ctx := context.Background()
	ref := "gm:" + testNadiaConv
	bridge := &sendBridge{reply: sent(200, map[string]any{"message_id": "msg-1"})}
	conn, _ := openWithTransport(t, baseSettings(), bridge, nil)
	if _, err := conn.SendChat(ctx, authorize(t, ref), core.ChatMessageWrite{ChatRef: ref, Body: "Hi"}); err != nil {
		t.Fatal(err)
	}
	if got := bridge.request.URL.Scheme + "://" + bridge.request.URL.Host; got != testBaseURL {
		t.Fatalf("the token goes to the configured bridge only, got %s", got)
	}
}
