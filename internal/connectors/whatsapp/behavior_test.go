package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func TestWhatsAppCollectBehavior(t *testing.T) {
	ctx := context.Background()
	calls := 0
	// Scope without_teams / notes makes zero HTTP calls.
	noopConn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("unexpected call")
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []core.CollectScope{core.CollectWithoutTeams, core.CollectNotes} {
		col, err := noopConn.Collect(ctx, core.CollectRequest{
			Scope:   scope,
			Cursors: core.ConnectorCursors{"chats": json.RawMessage(`{}`)},
		})
		if err != nil || len(col.Messages) != 0 || len(col.Channels) != 0 {
			t.Fatalf("scope %q unexpected: %+v, %v", scope, col, err)
		}
	}
	if calls != 0 {
		t.Fatalf("expected 0 HTTP calls for excluded scopes, got %d", calls)
	}

	// Incremental collection + partial failure freezes failing chat cursor.
	failGroup := false
	chatsData := []map[string]any{
		{"jid": testNadiaJID, "name": "Nadia Essai"},
		{"jid": testGroupJID, "name": "Family"},
	}
	msgsByChat := map[string][]map[string]any{
		testNadiaJID: {
			{"id": "W1", "chat_jid": testNadiaJID, "sender_jid": testNadiaJID, "content": "One", "timestamp": "2026-01-15T09:00:00Z"},
		},
		testGroupJID: {
			{"id": "G1", "chat_jid": testGroupJID, "sender_jid": testClaireJID, "content": "Hi", "timestamp": "2026-01-15T08:00:00Z"},
		},
	}
	var seenHeaders []http.Header
	rt := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		seenHeaders = append(seenHeaders, req.Header.Clone())
		switch req.URL.EscapedPath() {
		case "/chats":
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": chatsData}}), nil
		case "/chat/" + wire.QuotePath(testNadiaJID) + "/messages":
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": msgsByChat[testNadiaJID]}}), nil
		case "/chat/" + wire.QuotePath(testClaireJID) + "/messages":
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": msgsByChat[testClaireJID]}}), nil
		case "/chat/" + wire.QuotePath(testGroupJID) + "/messages":
			if failGroup {
				return jsonHTTPResponse(500, map[string]any{"error": "boom"}), nil
			}
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": msgsByChat[testGroupJID]}}), nil
		default:
			return jsonHTTPResponse(404, map[string]any{}), nil
		}
	})
	conn, err := openWithTransport(t, baseSettings(), rt, nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := conn.Collect(ctx, core.CollectRequest{})
	if err != nil || !first.FirstPass || len(first.Messages) != 2 {
		t.Fatalf("first collect: %+v, %v", first, err)
	}
	if len(seenHeaders) == 0 || seenHeaders[0].Get("X-Device-Id") != testDeviceID ||
		seenHeaders[0].Get("Accept") != "application/json" ||
		!strings.HasPrefix(seenHeaders[0].Get("Authorization"), "Basic ") {
		t.Fatalf("missing auth/device/accept headers: %+v", seenHeaders)
	}

	// Second pass: group fails, Nadia has one new message.
	failGroup = true
	msgsByChat[testNadiaJID] = append(msgsByChat[testNadiaJID], map[string]any{
		"id": "W2", "chat_jid": testNadiaJID, "sender_jid": testNadiaJID, "content": "Two", "timestamp": "2026-01-15T09:10:00Z",
	})
	second, err := conn.Collect(ctx, core.CollectRequest{Cursors: first.Cursors})
	if err != nil {
		t.Fatalf("partial collect failed: %v", err)
	}
	if len(second.Messages) != 1 || second.Messages[0].Ref != "wa:W2" {
		t.Fatalf("expected only wa:W2, got %+v", second.Messages)
	}
	if len(second.Warnings) != 1 || !strings.Contains(second.Warnings[0], testGroupJID) {
		t.Fatalf("expected warning naming failed chat, got %v", second.Warnings)
	}
	var c1, c2 map[string]chatCursor
	_ = json.Unmarshal(first.Cursors["chats"], &c1)
	_ = json.Unmarshal(second.Cursors["chats"], &c2)
	if c2["wa:"+testGroupJID].TS != c1["wa:"+testGroupJID].TS || c2["wa:"+testNadiaJID].TS != "2026-01-15T09:10:00Z" {
		t.Fatalf("cursor mismatch: before=%+v after=%+v", c1, c2)
	}

	// New contact discovered after initial pass keeps recent messages (after latest_ts - 1h) only.
	failGroup = false
	chatsData = append(chatsData, map[string]any{"jid": testClaireJID, "name": "Claire Essai"})
	msgsByChat[testClaireJID] = []map[string]any{
		{"id": "C-OLD", "chat_jid": testClaireJID, "sender_jid": testClaireJID, "content": "Old", "timestamp": "2026-01-15T07:00:00Z"},
		{"id": "C-NEW", "chat_jid": testClaireJID, "sender_jid": testClaireJID, "content": "Recent", "timestamp": "2026-01-15T08:30:00Z"},
	}
	third, err := conn.Collect(ctx, core.CollectRequest{Cursors: second.Cursors})
	if err != nil {
		t.Fatalf("third collect failed: %v", err)
	}
	if len(third.Messages) != 1 || third.Messages[0].Ref != "wa:C-NEW" {
		t.Fatalf("expected only wa:C-NEW from new contact, got %+v", third.Messages)
	}

	// One corrupted chat cursor entry is skipped while the remaining valid cursors stay incremental.
	msgsByChat[testNadiaJID] = append(msgsByChat[testNadiaJID], map[string]any{
		"id": "W3", "chat_jid": testNadiaJID, "sender_jid": testNadiaJID, "content": "Three", "timestamp": "2026-01-15T09:20:00Z",
	})
	corruptRaw := json.RawMessage(`{"wa:` + testNadiaJID + `":{"ts":"2026-01-15T09:10:00Z","vus":["wa:W1","wa:W2"]},"wa:` + testGroupJID + `":{"ts":"2026-01-15T08:00:00Z","vus":["wa:G1"]},"wa:` + testClaireJID + `":{"ts":"2026-01-15T08:30:00Z","vus":["wa:C-OLD","wa:C-NEW"]},"wa:corrupt":"bad","wa:nil":null}`)
	fourth, err := conn.Collect(ctx, core.CollectRequest{Cursors: core.ConnectorCursors{"chats": corruptRaw}})
	if err != nil {
		t.Fatalf("collect with one corrupted cursor failed: %v", err)
	}
	if fourth.FirstPass || len(fourth.Messages) != 1 || fourth.Messages[0].Ref != "wa:W3" {
		t.Fatalf("expected incremental pass keeping valid cursor only, got %+v", fourth)
	}
}

func TestWhatsAppWritesAndGuards(t *testing.T) {
	ctx := context.Background()
	ref := "wa:" + testNadiaJID
	authMsg, err := contracttest.Authorize(core.PreflightActionMessage, ref)
	if err != nil {
		t.Fatal(err)
	}

	// Draft mode refuses with certain failure and 0 HTTP calls.
	draftSettings := baseSettings()
	draftSettings["ENVOI"] = "brouillon"
	postCalls := 0
	draftConn, err := openWithTransport(t, draftSettings, stubRoundTripper(func(*http.Request) (*http.Response, error) {
		postCalls++
		return jsonHTTPResponse(200, map[string]any{}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := draftConn.SendChat(ctx, authMsg, core.ChatMessageWrite{ChatRef: ref, Body: "Hi"}); err == nil {
		t.Fatal("expected draft mode SendChat refusal")
	} else if core.WriteMayHaveLeft(err) {
		t.Fatalf("draft mode refusal must be certain, got %v", err)
	}
	if postCalls != 0 {
		t.Fatalf("expected 0 HTTP calls in draft mode, got %d", postCalls)
	}

	// Direct mode checks: Idempotency-Key, uncertain without message_id, content redaction, unsupported ops.
	var lastReq *http.Request
	var respMode string
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		postCalls++
		lastReq = req
		if respMode == "missing_id" {
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"status": "ok"}}), nil
		}
		return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"message_id": "WAMSG-SYNTH-1"}}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}

	postCalls = 0
	if _, err := conn.SendChat(ctx, authMsg, core.ChatMessageWrite{ChatRef: ref, Body: "SecretBodyContent"}); err != nil {
		t.Fatalf("SendChat failed: %v", err)
	}
	if postCalls != 1 || !strings.HasPrefix(lastReq.Header.Get("Idempotency-Key"), "visum-PF-1-") {
		t.Fatalf("unexpected POST count (%d) or Idempotency-Key (%q)", postCalls, lastReq.Header.Get("Idempotency-Key"))
	}

	respMode = "missing_id"
	postCalls = 0
	if _, err := conn.SendChat(ctx, authMsg, core.ChatMessageWrite{ChatRef: ref, Body: "Ping"}); err == nil {
		t.Fatal("expected uncertain error when message_id is missing")
	} else if !core.WriteMayHaveLeft(err) || postCalls != 1 {
		t.Fatalf("expected uncertain single POST, got err=%v calls=%d", err, postCalls)
	}

	// Too-long body must be refused with 0 HTTP calls and must never leak message body into error.
	postCalls = 0
	secretBody := strings.Repeat("Z", MaxTextRunes+10)
	if _, err := conn.SendChat(ctx, authMsg, core.ChatMessageWrite{ChatRef: ref, Body: secretBody}); err == nil {
		t.Fatal("expected too-long body refusal")
	} else if strings.Contains(err.Error(), "ZZZZ") || postCalls != 0 {
		t.Fatalf("body leaked or HTTP called: err=%v calls=%d", err, postCalls)
	}

	// HTML, images, invalid refs, group creation, and owner mail are refused with 0 HTTP calls.
	if _, err := conn.SendChat(ctx, authMsg, core.ChatMessageWrite{ChatRef: ref, Body: "<b>hi</b>", HTML: true}); err == nil || postCalls != 0 {
		t.Fatalf("expected HTML refusal, err=%v calls=%d", err, postCalls)
	}
	if _, err := conn.SendChat(ctx, authMsg, core.ChatMessageWrite{
		ChatRef: ref, Body: "img", Images: []core.OutgoingFile{{Name: "a.png"}},
	}); err == nil || postCalls != 0 {
		t.Fatalf("expected image refusal, err=%v calls=%d", err, postCalls)
	}
	authGroup, _ := contracttest.Authorize(core.PreflightActionMessage, "chat-groupe-nouveau:7,8")
	if _, err := conn.OpenChat(ctx, authGroup, core.NewChatWrite{
		TargetRef: "chat-groupe-nouveau:7,8",
		Recipients: []core.ChatTarget{
			{User: testNadiaJID},
			{User: testClaireJID},
		},
		Body: "Hi group",
	}); err == nil || postCalls != 0 {
		t.Fatalf("expected group OpenChat refusal, err=%v calls=%d", err, postCalls)
	}
	authOwnerMail, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteOwnerMailRef)
	if _, err := conn.SendOwnerMail(ctx, authOwnerMail, core.OwnerMailWrite{Subject: "S", Text: "B"}); err == nil || postCalls != 0 {
		t.Fatalf("expected SendOwnerMail refusal, err=%v calls=%d", err, postCalls)
	}

	// Invalid/traversal references refused before any HTTP call.
	for _, badRef := range []string{"", "../etc/passwd", "wa:bad/path@s.whatsapp.net", "wa:id?x=1@s.whatsapp.net", "not-a-phone"} {
		if _, err := conn.ReadChat(ctx, core.ChatQuery{Ref: badRef}); err == nil || postCalls != 0 {
			t.Fatalf("ReadChat(%q) should fail before HTTP: err=%v calls=%d", badRef, err, postCalls)
		}
		if _, err := conn.ChatMembers(ctx, badRef); err == nil || postCalls != 0 {
			t.Fatalf("ChatMembers(%q) should fail before HTTP: err=%v calls=%d", badRef, err, postCalls)
		}
		badAuth, _ := contracttest.Authorize(core.PreflightActionMessage, badRef)
		if badRef != "" {
			if _, err := conn.SendChat(ctx, badAuth, core.ChatMessageWrite{ChatRef: badRef, Body: "Hi"}); err == nil || postCalls != 0 {
				t.Fatalf("SendChat(%q) should fail before HTTP: err=%v calls=%d", badRef, err, postCalls)
			}
		}
	}
}

func TestWhatsAppAttachmentsAndMembers(t *testing.T) {
	ctx := context.Background()

	// 1:1 ChatMembers makes 0 HTTP calls; ReadMail is refused.
	zeroCalls := 0
	zeroConn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		zeroCalls++
		return jsonHTTPResponse(404, map[string]any{}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	members, err := zeroConn.ChatMembers(ctx, "wa:"+testNadiaJID)
	if err != nil || len(members) != 2 || zeroCalls != 0 {
		t.Fatalf("1:1 ChatMembers: members=%+v err=%v calls=%d", members, err, zeroCalls)
	}
	if _, err := zeroConn.ReadMail(ctx, "wa:M1"); err == nil || zeroCalls != 0 {
		t.Fatalf("ReadMail should refuse with 0 calls: err=%v calls=%d", err, zeroCalls)
	}
	if _, err := zeroConn.ReadAttachment(ctx, core.AttachmentQuery{FileID: "WAMSGV1"}); err == nil || zeroCalls != 0 {
		t.Fatalf("ReadAttachment without :: should refuse with 0 calls: err=%v calls=%d", err, zeroCalls)
	}

	// SSRF and redirect guards on ReadAttachment file_url / file_path.
	for _, tc := range []struct {
		name     string
		filePath string
		fileURL  string
		fileSize int
		redir    string
	}{
		{"traversal file_path", "../../secret.ogg", testBaseURL + "/statics/secret.ogg", 10, ""},
		{"external host", "statics/note.ogg", "https://gowa.example.test/statics/note.ogg", 10, ""},
		{"different loopback port", "statics/note.ogg", "http://127.0.0.1:3001/statics/note.ogg", 10, ""},
		{"path .. in file_url", "statics/note.ogg", testBaseURL + "/statics/../secret.ogg", 10, ""},
		{"size mismatch", "statics/note.ogg", testBaseURL + "/statics/note.ogg", 9999, ""},
		{"302 redirect refused", "statics/note.ogg", testBaseURL + "/statics/note.ogg", 16, "https://evil.example.test/leak"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
				paths = append(paths, req.URL.EscapedPath())
				if strings.HasSuffix(req.URL.EscapedPath(), "/download") {
					return jsonHTTPResponse(200, map[string]any{
						"results": map[string]any{
							"filename":  "note.ogg",
							"file_path": tc.filePath,
							"file_url":  tc.fileURL,
							"file_size": tc.fileSize,
						},
					}), nil
				}
				if tc.redir != "" {
					return textHTTPResponse(http.StatusFound, "", http.Header{"Location": {tc.redir}}), nil
				}
				return textHTTPResponse(http.StatusOK, "fake-voice-bytes", nil), nil
			}), nil)
			if err != nil {
				t.Fatal(err)
			}
			_, err = conn.ReadAttachment(ctx, core.AttachmentQuery{
				MessageRef: "wa:WAMSGV1",
				FileID:     testNadiaJID + "::WAMSGV1",
			})
			if err == nil {
				t.Fatalf("%s: expected error", tc.name)
			}
			if tc.redir == "" && tc.name != "size mismatch" && slices.Contains(paths, "/statics/note.ogg") {
				t.Fatalf("%s: forbidden file_url was fetched: %v", tc.name, paths)
			}
			if len(paths) > 2 {
				t.Fatalf("%s: unexpected redirect followed: %v", tc.name, paths)
			}
		})
	}

	// HTTPS->HTTP downgrade on file_url is refused before any fetch.
	httpsSettings := baseSettings()
	httpsSettings["WHATSAPP_URL"] = "https://gowa.example.test"
	var downgradePaths []string
	httpsConn, err := openWithTransport(t, httpsSettings, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		downgradePaths = append(downgradePaths, req.URL.String())
		return jsonHTTPResponse(200, map[string]any{
			"results": map[string]any{
				"filename": "note.ogg",
				"file_url": "http://gowa.example.test/statics/note.ogg",
			},
		}), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := httpsConn.ReadAttachment(ctx, core.AttachmentQuery{
		MessageRef: "wa:WAMSGV1",
		FileID:     testNadiaJID + "::WAMSGV1",
	}); err == nil || len(downgradePaths) != 1 {
		t.Fatalf("expected HTTPS->HTTP downgrade refusal after 1 request, got err=%v paths=%v", err, downgradePaths)
	}
}
