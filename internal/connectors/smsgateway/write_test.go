package smsgateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func smsGatewayWriteCases(t *testing.T) []contracttest.WriteCase {
	t.Helper()
	return []contracttest.WriteCase{
		{
			Name:      "send chat",
			Action:    core.PreflightActionMessage,
			TargetRef: "sms:" + testNadiaTel,
			Tape:      contracttest.LoadExchanges(t, recorded, "testdata/send_chat.json"),
			Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
				return c.(core.ConnectorWrite).SendChat(ctx, auth, core.ChatMessageWrite{
					ChatRef: "sms:" + testNadiaTel, Body: "Hello there",
				})
			},
			Check: func(t *testing.T, receipt any) {
				got := receipt.(core.WriteReceipt)
				if got.MessageRef != "sms:sms-sent-1" || got.Status != http.StatusAccepted {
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
					Recipients: []core.ChatTarget{{Name: "Claire", Phone: testClaireTel, By: "telephone"}},
					Body:       "First hello",
				})
			},
			Check: func(t *testing.T, receipt any) {
				got := receipt.(core.NewChatReceipt)
				if got.ChatRef != "sms:"+testClaireTel || got.MessageRef != "sms:sms-open-1" ||
					len(got.Members) != 1 || got.Members[0].Phone != testClaireTel {
					t.Fatalf("unexpected OpenChat receipt: %+v", got)
				}
			},
		},
	}
}

func authorize(t *testing.T, ref string) core.WriteAuthorization {
	t.Helper()
	auth, err := contracttest.Authorize(core.PreflightActionMessage, ref)
	if err != nil {
		t.Fatal(err)
	}
	return auth
}

func TestSendPostsOnceAndClassifiesVerificationStates(t *testing.T) {
	ctx := context.Background()
	ref := "sms:" + testNadiaTel
	auth := authorize(t, ref)

	var posts int
	var postBody map[string]any
	var verifyReply func() *http.Response
	var verifyErr error
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost && req.URL.EscapedPath() == "/messages" {
			posts++
			raw, _ := io.ReadAll(req.Body)
			_ = json.Unmarshal(raw, &postBody)
			return jsonResponse(202, map[string]any{
				"id": postBody["id"], "state": "Pending",
				"recipients": []map[string]any{{"phoneNumber": testNadiaTel, "state": "Pending"}},
			}), nil
		}
		if verifyErr != nil {
			return nil, verifyErr
		}
		return verifyReply(), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}

	// Success: deterministic id <= 36, single POST, exact payload.
	verifyReply = func() *http.Response {
		return jsonResponse(200, map[string]any{
			"id": "visum-x", "state": "Pending",
			"recipients": []map[string]any{{"phoneNumber": testNadiaTel, "state": "Pending"}},
		})
	}
	receipt, err := conn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "SecretBodyContent"})
	if err != nil || posts != 1 {
		t.Fatalf("SendChat failed: %v posts=%d", err, posts)
	}
	detID, _ := postBody["id"].(string)
	if !strings.HasPrefix(detID, "visum-") || len(detID) > 36 || receipt.MessageRef != "sms:"+detID {
		t.Fatalf("unexpected deterministic id %q / receipt %+v", detID, receipt)
	}
	textObj, _ := postBody["textMessage"].(map[string]any)
	nums, _ := postBody["phoneNumbers"].([]any)
	if textObj["text"] != "SecretBodyContent" || len(nums) != 1 || nums[0] != testNadiaTel || postBody["withDeliveryReport"] != true {
		t.Fatalf("unexpected POST payload: %+v", postBody)
	}

	// Verification showing all recipients Failed (without Sent/Delivered) is a certain failure, never retried.
	posts = 0
	verifyReply = func() *http.Response {
		return jsonResponse(200, map[string]any{
			"id": detID, "state": "Failed",
			"recipients": []map[string]any{{"phoneNumber": testNadiaTel, "state": "Failed"}},
		})
	}
	_, err = conn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "Hello"})
	if err == nil || core.WriteMayHaveLeft(err) || posts != 1 {
		t.Fatalf("expected certain Failed error with 1 POST, got err=%v posts=%d", err, posts)
	}

	// Ambiguous Failed states (missing recipients, mixed recipients, Sent in states, or verify timeout/unreadable) are uncertain.
	uncertainCases := []struct {
		name  string
		reply func() *http.Response
		err   error
	}{
		{"absent recipients", func() *http.Response { return jsonResponse(200, map[string]any{"id": detID, "state": "Failed"}) }, nil},
		{"empty recipients", func() *http.Response {
			return jsonResponse(200, map[string]any{"id": detID, "state": "Failed", "recipients": []any{}})
		}, nil},
		{"mixed recipients", func() *http.Response {
			return jsonResponse(200, map[string]any{
				"id": detID, "state": "Failed",
				"recipients": []map[string]any{{"state": "Failed"}, {"state": "Sent"}},
			})
		}, nil},
		{"sent in states", func() *http.Response {
			return jsonResponse(200, map[string]any{
				"id": detID, "state": "Failed",
				"recipients": []map[string]any{{"state": "Failed"}},
				"states":     map[string]any{"Sent": "2026-12-10T10:00:00Z"},
			})
		}, nil},
		{"verify unreadable", func() *http.Response { return textResponse(200, "<html>", nil) }, nil},
		{"verify error", nil, errors.New("boom")},
	}
	for _, tc := range uncertainCases {
		posts = 0
		verifyReply, verifyErr = tc.reply, tc.err
		_, err := conn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "Hello"})
		if !core.WriteMayHaveLeft(err) || posts != 1 {
			t.Fatalf("%s: expected 1 uncertain POST, got err=%v posts=%d", tc.name, err, posts)
		}
	}
}

func TestSendRefusalsAndPostFailures(t *testing.T) {
	ctx := context.Background()
	ref := "sms:" + testNadiaTel
	auth := authorize(t, ref)

	// Unreadable 200 on POST /messages is uncertain and never leaks body or secret.
	posts := 0
	badPostConn, _ := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		posts++
		return textResponse(200, "<html>", nil), nil
	}), nil)
	_, err := badPostConn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "SecretPing"})
	if !core.WriteMayHaveLeft(err) || posts != 1 ||
		strings.Contains(err.Error(), "SecretPing") || strings.Contains(err.Error(), testSecretPass) {
		t.Fatalf("unreadable POST must be uncertain without leaks: err=%v posts=%d", err, posts)
	}

	// Draft mode, empty body, over-limit body, HTML, images, groups, owner mail, bad target make 0 HTTP calls.
	draftSettings := baseSettings()
	draftSettings["ENVOI"] = "brouillon"
	draftPosts := 0
	draftConn, _ := openWithTransport(t, draftSettings, stubRoundTripper(func(*http.Request) (*http.Response, error) {
		draftPosts++
		return nil, errors.New("unexpected call")
	}), nil)
	if _, err := draftConn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "Hi"}); err == nil || core.WriteMayHaveLeft(err) || draftPosts != 0 {
		t.Fatalf("draft mode must fail certainly with 0 calls: err=%v posts=%d", err, draftPosts)
	}

	calls := 0
	conn, _ := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("unexpected call")
	}), nil)
	secretLong := strings.Repeat("Z", MaxTextRunes+5)
	for name, call := range map[string]func() error{
		"empty body": func() error {
			_, e := conn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "  "})
			return e
		},
		"too long": func() error {
			_, e := conn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: secretLong})
			return e
		},
		"html": func() error {
			_, e := conn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "<b>hi</b>", HTML: true})
			return e
		},
		"images": func() error {
			_, e := conn.SendChat(ctx, auth, core.ChatMessageWrite{ChatRef: ref, Body: "hi", Images: []core.OutgoingFile{{Name: "a.png"}}})
			return e
		},
		"bad target": func() error {
			badAuth := authorize(t, "sms:INFO-EXAMPLE")
			_, e := conn.SendChat(ctx, badAuth, core.ChatMessageWrite{ChatRef: "sms:INFO-EXAMPLE", Body: "hi"})
			return e
		},
		"group open": func() error {
			gAuth := authorize(t, "chat-groupe:7")
			_, e := conn.OpenChat(ctx, gAuth, core.NewChatWrite{
				TargetRef:  "chat-groupe:7",
				Recipients: []core.ChatTarget{{Phone: testNadiaTel}, {Phone: testClaireTel}},
				Body:       "hi",
			})
			return e
		},
		"owner mail": func() error {
			mAuth, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteOwnerMailRef)
			_, e := conn.SendOwnerMail(ctx, mAuth, core.OwnerMailWrite{Subject: "S", Text: "B"})
			return e
		},
	} {
		err := call()
		if err == nil || core.WriteMayHaveLeft(err) || strings.Contains(err.Error(), "ZZZZ") {
			t.Fatalf("%s: expected certain refusal without content leak, got %v", name, err)
		}
	}
	if calls != 0 {
		t.Fatalf("refused writes must make 0 HTTP calls, got %d", calls)
	}
}
