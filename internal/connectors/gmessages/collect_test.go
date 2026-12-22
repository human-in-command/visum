package gmessages

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

type fakeBridge struct {
	t        *testing.T
	chats    []map[string]any
	messages map[string][]map[string]any
	failChat map[string]bool
	seen     []string
	accepts  []string
}

func (b *fakeBridge) RoundTrip(req *http.Request) (*http.Response, error) {
	b.t.Helper()
	path := req.URL.EscapedPath()
	b.seen = append(b.seen, path)
	b.accepts = append(b.accepts, req.Header.Get("Accept"))
	if path == "/chats" {
		return jsonResponse(200, listBody(b.chats, false, "")), nil
	}
	for conv, msgs := range b.messages {
		if path == "/chats/"+conv+"/messages" {
			if b.failChat[conv] {
				return jsonResponse(500, map[string]any{"ok": false}), nil
			}
			return jsonResponse(200, listBody(msgs, false, "")), nil
		}
	}
	return jsonResponse(404, map[string]any{"ok": false}), nil
}

func (b *fakeBridge) count(path string) int {
	n := 0
	for _, seen := range b.seen {
		if seen == path {
			n++
		}
	}
	return n
}

func owner() map[string]any {
	return map[string]any{"id": "p-me", "number": testOwnerTel, "identifier_type": "phone", "is_me": true, "is_visible": true}
}

func person(id, number, name string) map[string]any {
	return map[string]any{"id": id, "number": number, "identifier_type": "phone", "name": name, "is_visible": true}
}

func chatPayload(id, name string, unread any, lastID, lastAt string, participants ...map[string]any) map[string]any {
	chat := map[string]any{
		"id": id, "name": name, "status": "active", "last_message_id": lastID, "last_message_timestamp": lastAt,
		"participants": participants,
	}
	if unread != nil {
		chat["unread"] = unread
	}
	return chat
}

func messagePayload(id, conv, at, text, senderID, number string, mine bool) map[string]any {
	return map[string]any{
		"id": id, "conversation_id": conv, "timestamp": at, "text": text, "is_from_me": mine,
		"sender_participant_id": senderID, "sender_number": number, "sender_identifier_type": "phone",
	}
}

func newBridge(t *testing.T) *fakeBridge {
	nadia, claire := person("p-nadia", testNadiaTel, "Nadia Essai"), person("p-claire", testClaireTel, "Claire Essai")
	return &fakeBridge{
		t: t,
		chats: []map[string]any{
			chatPayload(testNadiaConv, "Nadia Essai", true, "msg-n2", "2026-01-15T09:05:00Z", owner(), nadia),
			chatPayload(testGroupConv, "Famille", false, "msg-g1", "2026-01-15T08:10:00Z", owner(), nadia, claire),
		},
		messages: map[string][]map[string]any{
			testNadiaConv: {
				messagePayload("msg-n1", testNadiaConv, "2026-01-15T09:00:00Z", "Bonjour", "p-nadia", testNadiaTel, false),
				messagePayload("msg-n2", testNadiaConv, "2026-01-15T09:05:00Z", "Salut", "p-me", testOwnerTel, true),
			},
			testGroupConv: {messagePayload("msg-g1", testGroupConv, "2026-01-15T08:10:00Z", "Hi", "p-claire", testClaireTel, false)},
		},
		failChat: map[string]bool{},
	}
}

func decodeCursors(t *testing.T, col core.Collection) map[string]chatCursor {
	t.Helper()
	var cursors map[string]chatCursor
	if err := json.Unmarshal(col.Cursors["chats"], &cursors); err != nil {
		t.Fatalf("decode cursors: %v", err)
	}
	return cursors
}

func TestCollectIncrementalReadStatesAndFrozenChat(t *testing.T) {
	ctx := context.Background()
	bridge := newBridge(t)
	conn, err := openWithTransport(t, baseSettings(), bridge, nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := conn.Collect(ctx, core.CollectRequest{})
	if err != nil || len(first.Messages) != 3 || len(first.ReadStates) != 0 {
		t.Fatalf("first pass: %+v %v", first, err)
	}
	for _, accept := range bridge.accepts {
		if accept != "application/json" {
			t.Fatalf("every list read asks for JSON, got %q", accept)
		}
	}

	// The owner reads Nadia on the phone; nothing else moved: no message request, one read state. The group chat
	// fails: its cursor stays, its warning is told, and no read state is invented.
	bridge.chats[0]["unread"] = false
	bridge.chats[1]["last_message_id"], bridge.chats[1]["last_message_timestamp"] = "msg-g2", "2026-01-15T08:20:00Z"
	bridge.failChat[testGroupConv] = true
	second, err := conn.Collect(ctx, core.CollectRequest{Cursors: first.Cursors})
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}
	wantState := core.SourceReadState{ChannelRef: "gm:" + testNadiaConv, Unread: false, LastMessageRef: "gm:msg-n2"}
	if len(second.ReadStates) != 1 || second.ReadStates[0] != wantState {
		t.Fatalf("expected the read state of the phone, got %+v", second.ReadStates)
	}
	if bridge.count("/chats/"+testNadiaConv+"/messages") != 1 {
		t.Fatalf("an unchanged chat is not read again: %v", bridge.seen)
	}
	if len(second.Messages) != 0 || len(second.Warnings) != 1 || !strings.Contains(second.Warnings[0], testGroupConv) {
		t.Fatalf("expected one warning naming the failed chat: %+v", second)
	}
	before, after := decodeCursors(t, first), decodeCursors(t, second)
	if after["gm:"+testGroupConv].TS != before["gm:"+testGroupConv].TS || after["gm:"+testGroupConv].LastID != "msg-g1" {
		t.Fatalf("the cursor of a failed chat must stay: before=%+v after=%+v", before, after)
	}
	if known := after["gm:"+testNadiaConv].Unread; known == nil || *known {
		t.Fatalf("the new read state is kept: %+v", after["gm:"+testNadiaConv])
	}

	// The group recovers and the bridge stops telling the unread flag: a missing flag is not "read".
	bridge.failChat[testGroupConv] = false
	bridge.messages[testGroupConv] = append(bridge.messages[testGroupConv],
		messagePayload("msg-g2", testGroupConv, "2026-01-15T08:20:00Z", "Again", "p-claire", testClaireTel, false))
	delete(bridge.chats[0], "unread")
	delete(bridge.chats[1], "unread")
	third, err := conn.Collect(ctx, core.CollectRequest{Cursors: second.Cursors})
	if err != nil || len(third.Warnings) != 0 || len(third.ReadStates) != 0 {
		t.Fatalf("third pass: %+v %v", third, err)
	}
	if len(third.Messages) != 1 || third.Messages[0].Ref != "gm:msg-g2" {
		t.Fatalf("expected only the new group message, got %+v", third.Messages)
	}
	last := decodeCursors(t, third)
	if known := last["gm:"+testGroupConv].Unread; known == nil || *known {
		t.Fatalf("an unknown state keeps the last known one: %+v", last["gm:"+testGroupConv])
	}
}

func TestCollectNeverReadsAnUnknownStateAsRead(t *testing.T) {
	ctx := context.Background()
	bridge := newBridge(t)
	for _, chat := range bridge.chats {
		delete(chat, "unread")
	}
	conn, err := openWithTransport(t, baseSettings(), bridge, nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := conn.Collect(ctx, core.CollectRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for ref, cur := range decodeCursors(t, first) {
		if cur.Unread != nil {
			t.Fatalf("%s: the bridge told nothing, the cursor must not say read: %+v", ref, cur)
		}
	}
	bridge.chats[0]["unread"] = true
	bridge.chats[1]["unread"] = false
	second, err := conn.Collect(ctx, core.CollectRequest{Cursors: first.Cursors})
	if err != nil || len(second.ReadStates) != 0 {
		t.Fatalf("a first known state is no change: %+v %v", second.ReadStates, err)
	}
}

func TestCollectChatDiscoveredLaterKeepsTheRecentWindowOnly(t *testing.T) {
	ctx := context.Background()
	bridge := newBridge(t)
	conn, err := openWithTransport(t, baseSettings(), bridge, nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := conn.Collect(ctx, core.CollectRequest{})
	if err != nil {
		t.Fatal(err)
	}
	bridge.chats = append(bridge.chats, chatPayload("conv-claire", "Claire Essai", true, "msg-c2", "2026-01-15T08:30:00Z",
		owner(), person("p-claire", testClaireTel, "Claire Essai")))
	bridge.messages["conv-claire"] = []map[string]any{
		messagePayload("msg-c1", "conv-claire", "2026-01-15T07:00:00Z", "Old", "p-claire", testClaireTel, false),
		messagePayload("msg-c2", "conv-claire", "2026-01-15T08:30:00Z", "Recent", "p-claire", testClaireTel, false),
	}
	second, err := conn.Collect(ctx, core.CollectRequest{Cursors: first.Cursors})
	if err != nil {
		t.Fatal(err)
	}
	// The latest known cursor is 09:05: the window opens at 08:05.
	if len(second.Messages) != 1 || second.Messages[0].Ref != "gm:msg-c2" || len(second.Channels) != 1 {
		t.Fatalf("expected only the recent message of the new chat, got %+v", second)
	}
}

func TestCollectHotChatIsReadAgainAndScopesAreEmpty(t *testing.T) {
	ctx := context.Background()
	bridge := newBridge(t)
	conn, err := openWithTransport(t, baseSettings(), bridge, nil)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := conn.Collect(ctx, core.CollectRequest{})
	before := bridge.count("/chats/" + testNadiaConv + "/messages")
	if _, err := conn.Collect(ctx, core.CollectRequest{Cursors: first.Cursors}); err != nil ||
		bridge.count("/chats/"+testNadiaConv+"/messages") != before {
		t.Fatalf("an unchanged chat is skipped: %v", err)
	}
	if _, err := conn.Collect(ctx, core.CollectRequest{Cursors: first.Cursors, HotChats: []string{"gm:" + testNadiaConv}}); err != nil ||
		bridge.count("/chats/"+testNadiaConv+"/messages") != before+1 {
		t.Fatalf("a hot chat is read again: %v", err)
	}
	requests := len(bridge.seen)
	for _, scope := range []core.CollectScope{core.CollectWithoutTeams, core.CollectNotes} {
		col, err := conn.Collect(ctx, core.CollectRequest{Scope: scope, Cursors: first.Cursors})
		if err != nil || len(col.Messages) != 0 || string(col.Cursors["chats"]) != string(first.Cursors["chats"]) {
			t.Fatalf("scope %q reads nothing and keeps the cursors: %+v %v", scope, col, err)
		}
	}
	if len(bridge.seen) != requests {
		t.Fatal("a scope without chats makes no call")
	}
}

func TestCollectSkipsUnsafeConversationIDsWithAWarning(t *testing.T) {
	bridge := newBridge(t)
	bridge.chats = append(bridge.chats, chatPayload("a/../b", "Odd", true, "m", "2026-01-15T09:10:00Z", owner()))
	conn, err := openWithTransport(t, baseSettings(), bridge, nil)
	if err != nil {
		t.Fatal(err)
	}
	col, err := conn.Collect(context.Background(), core.CollectRequest{})
	if err != nil || len(col.Warnings) != 1 || len(col.Messages) != 3 {
		t.Fatalf("expected the unsafe chat skipped with one warning: %+v %v", col, err)
	}
	for _, path := range bridge.seen {
		if strings.Contains(path, "..") {
			t.Fatalf("an unsafe reference reached a path: %s", path)
		}
	}
}

func TestListsThatCannotBeReadAreErrors(t *testing.T) {
	ctx := context.Background()
	for name, body := range map[string]string{
		"html":          "<html>login</html>",
		"cut json":      `{"ok":true,"results":{"data":[`,
		"empty":         "",
		"no results":    `{"ok":true}`,
		"data not list": `{"ok":true,"results":{"data":"x"}}`,
		"trailing text": `{"ok":true,"results":{"data":[]}} x`,
	} {
		conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
			return textResponse(200, body, nil), nil
		}), nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.Collect(ctx, core.CollectRequest{})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
			t.Fatalf("%s: expected an external error, got %v", name, err)
		}
	}

	// A null list is an empty one, and a second page that fails is never swallowed.
	conn, _ := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		return textResponse(200, `{"ok":true,"results":{"data":null,"pagination":{"has_more":false}}}`, nil), nil
	}), nil)
	if col, err := conn.Collect(ctx, core.CollectRequest{}); err != nil || len(col.Messages) != 0 || !col.FirstPass {
		t.Fatalf("a null list is empty: %+v %v", col, err)
	}
	for _, second := range []func() *http.Response{
		func() *http.Response { return textResponse(200, "<html>", nil) },
		func() *http.Response { return jsonResponse(500, map[string]any{}) },
	} {
		calls := 0
		conn, _ := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.Query().Get("cursor") == "" {
				return jsonResponse(200, listBody([]map[string]any{chatPayload("c1", "One", false, "m", "2026-01-15T09:00:00Z", owner())}, true, "next-1")), nil
			}
			return second(), nil
		}), nil)
		if _, err := conn.Collect(ctx, core.CollectRequest{}); err == nil || calls != 2 {
			t.Fatalf("a failing second page fails the read (calls=%d): %v", calls, err)
		}
	}
}

func TestChatListIsBoundedAndNeverLoops(t *testing.T) {
	ctx := context.Background()
	chatPages := 0
	conn, _ := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.EscapedPath() != "/chats" {
			return jsonResponse(200, listBody(nil, false, "")), nil
		}
		chatPages++
		return jsonResponse(200, listBody([]map[string]any{
			chatPayload("c"+strconv.Itoa(chatPages), "Chat", false, "", "", owner()),
		}, true, "cursor-"+strconv.Itoa(chatPages))), nil
	}), nil)
	col, err := conn.Collect(ctx, core.CollectRequest{})
	if err != nil || chatPages != maxChatPages {
		t.Fatalf("expected %d chat pages, got %d (%v)", maxChatPages, chatPages, err)
	}
	if len(col.Warnings) != 0 {
		t.Fatalf("a cut chat list must not warn on every pass: %v", col.Warnings)
	}

	repeated := 0
	conn, _ = openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.EscapedPath() != "/chats" {
			return jsonResponse(200, listBody(nil, false, "")), nil
		}
		repeated++
		return jsonResponse(200, listBody([]map[string]any{chatPayload("c", "Chat", false, "", "", owner())}, true, "same")), nil
	}), nil)
	if _, err := conn.Collect(ctx, core.CollectRequest{}); err != nil || repeated != 2 {
		t.Fatalf("a repeated cursor stops the list after %d requests: %v", repeated, err)
	}
}

func TestOwnerLearnsSIMNumbersFromChats(t *testing.T) {
	ctx := context.Background()
	settingsMap := baseSettings()
	delete(settingsMap, "GMESSAGES_PHONE")
	bridge := newBridge(t)
	conn, err := openWithTransport(t, settingsMap, bridge, nil)
	if err != nil {
		t.Fatal(err)
	}
	if account, _ := conn.Owner(ctx); len(account.Phones) != 0 {
		t.Fatalf("no number is known yet: %+v", account)
	}
	if _, err := conn.Collect(ctx, core.CollectRequest{}); err != nil {
		t.Fatal(err)
	}
	account, _ := conn.Owner(ctx)
	if !slices.Equal(account.Phones, []string{testOwnerTel}) || !slices.Equal(account.MessagingIDs, []string{"gm:" + testOwnerTel}) {
		t.Fatalf("the SIM number of the is_me participant is learned: %+v", account)
	}
}

func TestReadChatRefusesUnsafeReferencesWithoutACall(t *testing.T) {
	ctx := context.Background()
	calls := 0
	conn, _ := openWithTransport(t, baseSettings(), stubRoundTripper(func(*http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(200, listBody(nil, false, "")), nil
	}), nil)
	for _, ref := range []string{"", "gm:", "gm:../x", "a/b", `a\b`, "gm:+33639980002", "a?b", "a#b", "a%2Fb", "a b", "a\x00b"} {
		if _, err := conn.ReadChat(ctx, core.ChatQuery{Ref: ref}); err == nil {
			t.Fatalf("expected %q to be refused", ref)
		}
		if _, err := conn.ChatMembers(ctx, ref); err == nil {
			t.Fatalf("expected members of %q to be refused", ref)
		}
	}
	for _, id := range []string{"", "conv", "conv::msg", "conv::..::part", "../x::m::p", "c::m/x::p", "c::m::p/../q", "c::::p"} {
		if _, err := conn.ReadAttachment(ctx, core.AttachmentQuery{FileID: id}); err == nil {
			t.Fatalf("expected file id %q to be refused", id)
		}
	}
	if calls != 0 {
		t.Fatalf("a refused reference makes no call, got %d", calls)
	}
}

func TestChatMembersReadNationalNumbersWithAndWithoutDefaultCountryCode(t *testing.T) {
	ctx := context.Background()
	rt := stubRoundTripper(func(*http.Request) (*http.Response, error) {
		return jsonResponse(200, map[string]any{"ok": true, "results": map[string]any{"data": []map[string]any{
			person("p1", "06 39 98 00 03", "Claire Essai"),
		}}}), nil
	})
	without, _ := openWithTransport(t, baseSettings(), rt, nil)
	// visum#669: without a default country code the national number is no E.164 phone, but the
	// sender is still a member carrying its cleaned identifier as messaging identity.
	if members, err := without.ChatMembers(ctx, "gm:"+testGroupConv); err != nil || len(members) != 2 ||
		members[1].Phone != "" || members[1].MessagingID != "gm:0639980003" {
		t.Fatalf("without a default code the national number keeps its identifier as identity: %+v %v", members, err)
	}
	with, _ := openWithTransport(t, baseSettings(), rt, mapConfig{"general.default_country_code": "33"})
	members, err := with.ChatMembers(ctx, "gm:"+testGroupConv)
	if err != nil || len(members) != 2 || members[1].Phone != testClaireTel || members[1].MessagingID != "gm:"+testClaireTel {
		t.Fatalf("a national number is read with the default country code: %+v %v", members, err)
	}
}

func TestReadAttachmentGuards(t *testing.T) {
	ctx := context.Background()
	big := make([]byte, 64)
	serve := func(size int64, header http.Header) *Connector {
		conn, _ := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.EscapedPath(), "/messages") {
				att := []map[string]any{{"id": "part-1", "filename": "report.pdf", "mime_type": "application/pdf", "size": size}}
				msg := messagePayload("msg-1", "conv-x", "2026-01-15T09:00:00Z", "", "p", testNadiaTel, false)
				msg["attachments"] = att
				return jsonResponse(200, listBody([]map[string]any{msg}, false, "")), nil
			}
			return textResponse(200, string(big), header), nil
		}), nil)
		return conn
	}
	query := core.AttachmentQuery{MessageRef: "gm:msg-1", FileID: "conv-x::msg-1::part-1", MaxBytes: 32}
	if _, err := serve(40, nil).ReadAttachment(ctx, query); err == nil {
		t.Fatal("a file declared above the limit is refused before any download")
	}
	if _, err := serve(0, nil).ReadAttachment(ctx, query); err == nil {
		t.Fatal("a body above the limit is refused")
	}
	header := http.Header{"X-Attachment-Filename": {"../../evil.exe"}}
	conn := serve(0, header)
	got, err := conn.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "gm:msg-1", FileID: "conv-x::msg-9::part-1"})
	if err != nil || got.Name != "evil.exe" || len(got.Content) != 64 {
		t.Fatalf("a header name is made safe: %+v %v", got, err)
	}
}

func TestMessageCutWarningOnlyWhenChatHasCursor(t *testing.T) {
	ctx := context.Background()
	msgPages := 0
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.EscapedPath() == "/chats" {
			return jsonResponse(200, listBody([]map[string]any{
				chatPayload("c1", "Chat", false, "m-new", "2026-01-15T09:05:00Z", owner()),
			}, false, "")), nil
		}
		msgPages++
		return jsonResponse(200, listBody([]map[string]any{
			messagePayload("m"+strconv.Itoa(msgPages), "c1", "2026-01-15T09:05:00Z", "Hi", "p-me", testOwnerTel, true),
		}, true, "cursor-"+strconv.Itoa(msgPages))), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}

	first, err := conn.Collect(ctx, core.CollectRequest{})
	if err != nil || msgPages != maxMessagePages || len(first.Warnings) != 0 {
		t.Fatalf("first pass cut is expected without warning: pages=%d warnings=%v err=%v", msgPages, first.Warnings, err)
	}

	msgPages = 0
	prev := json.RawMessage(`{"gm:c1":{"ts":"2026-01-15T09:00:00Z","vus":["gm:m0"],"non_lu":false,"dernier_id":"m0"}}`)
	second, err := conn.Collect(ctx, core.CollectRequest{Cursors: core.ConnectorCursors{"chats": prev}})
	if err != nil || msgPages != maxMessagePages || len(second.Warnings) != 1 || !strings.Contains(second.Warnings[0], "c1") {
		t.Fatalf("expected warning when known chat messages are cut: pages=%d warnings=%v err=%v", msgPages, second.Warnings, err)
	}
	if len(first.Gaps) != 0 {
		t.Errorf("a first pass reports no gap: %+v", first.Gaps)
	}
	want := core.CollectionGap{Channel: "gm:c1", From: "2026-01-15T09:00:00Z", To: "2026-01-15T09:05:00Z", Reason: core.GapPageLimit}
	if len(second.Gaps) != 1 || second.Gaps[0] != want {
		t.Errorf("the cut window is a gap: %+v, want %+v", second.Gaps, want)
	}
}

func TestCutGapRunsToTheOldestMessageRead(t *testing.T) {
	read := []core.SourceMessage{{ReceivedAt: "2026-01-15T09:07:00Z"}, {ReceivedAt: "2026-01-15T09:03:00Z"}, {}}
	got := cutGap("gm:c1", "2026-01-15T09:00:00Z", read)
	if got.From != "2026-01-15T09:00:00Z" || got.To != "2026-01-15T09:03:00Z" || got.Reason != core.GapPageLimit {
		t.Errorf("cutGap = %+v", got)
	}
	if empty := cutGap("gm:c1", "", nil); empty.From != "" || empty.To != "" || empty.Channel != "gm:c1" {
		t.Errorf("unknown bounds stay empty for the store: %+v", empty)
	}
}

func TestCollectRereadsUnreadChatAndStopsBeforeOldCursor(t *testing.T) {
	ctx := context.Background()
	var msgCursors []string
	conn, err := openWithTransport(t, baseSettings(), stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.EscapedPath() == "/chats" {
			return jsonResponse(200, listBody([]map[string]any{
				chatPayload("conv-r", "Nadia Essai", true, "m3", "2026-01-15T09:10:00Z",
					owner(), person("p-nadia", testNadiaTel, "Nadia Essai")),
			}, false, "")), nil
		}
		if gotSince := req.URL.Query().Get("since"); gotSince != "" {
			t.Fatalf("revoir_lus must omit since, got %q", gotSince)
		}
		cursor := req.URL.Query().Get("cursor")
		msgCursors = append(msgCursors, cursor)
		if cursor == "" {
			m3 := messagePayload("m3", "conv-r", "2026-01-15T09:10:00Z", "New", "p-nadia", testNadiaTel, false)
			m3["status"] = "INCOMING_COMPLETE"
			m2 := messagePayload("m2", "conv-r", "2026-01-15T09:05:00Z", "Reply", "p-me", testOwnerTel, true)
			return jsonResponse(200, listBody([]map[string]any{m3, m2}, true, "p2")), nil
		}
		if cursor == "p2" {
			m1 := messagePayload("m1", "conv-r", "2026-01-15T09:00:00Z", "Read", "p-nadia", testNadiaTel, false)
			m1["status"] = "INCOMING_DISPLAYED"
			m0 := messagePayload("m0", "conv-r", "2026-01-15T08:50:00Z", "Older", "p-nadia", testNadiaTel, false)
			m0["status"] = "INCOMING_DISPLAYED"
			return jsonResponse(200, listBody([]map[string]any{m1, m0}, true, "p3")), nil
		}
		t.Fatalf("unexpected message page cursor %q after crossing stopBefore", cursor)
		return nil, nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}

	prev := json.RawMessage(`{"gm:conv-r":{"ts":"2026-01-15T09:05:00Z","vus":["gm:m1","gm:m2"],"non_lu":true,"dernier_id":"m2"}}`)
	col, err := conn.Collect(ctx, core.CollectRequest{Cursors: core.ConnectorCursors{"chats": prev}})
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	if !slices.Equal(msgCursors, []string{"", "p2"}) || len(col.Warnings) != 0 {
		t.Fatalf("expected stop after p2 without truncation warning: cursors=%v warnings=%v", msgCursors, col.Warnings)
	}
	if len(col.Messages) != 1 || col.Messages[0].Ref != "gm:m3" || col.Messages[0].Read == nil || *col.Messages[0].Read {
		t.Fatalf("expected only unread gm:m3, got %+v", col.Messages)
	}
	if len(col.Channels) != 1 || col.Channels[0].Unread == nil || !*col.Channels[0].Unread {
		t.Fatalf("expected channel Unread=true, got %+v", col.Channels)
	}
	if len(col.ReadStates) != 1 || col.ReadStates[0].ChannelRef != "gm:conv-r" ||
		col.ReadStates[0].MessageRef != "gm:m1" || col.ReadStates[0].Read == nil || !*col.ReadStates[0].Read {
		t.Fatalf("expected message read state for gm:m1, got %+v", col.ReadStates)
	}
}

func TestCollectIgnoresCorruptedCursorEntry(t *testing.T) {
	ctx := context.Background()
	bridge := newBridge(t)
	bridge.chats[0]["last_message_id"], bridge.chats[0]["last_message_timestamp"] = "msg-n3", "2026-01-15T09:10:00Z"
	bridge.messages[testNadiaConv] = append(bridge.messages[testNadiaConv],
		messagePayload("msg-n3", testNadiaConv, "2026-01-15T09:10:00Z", "Next", "p-nadia", testNadiaTel, false))
	conn, err := openWithTransport(t, baseSettings(), bridge, nil)
	if err != nil {
		t.Fatal(err)
	}

	corrupt := json.RawMessage(`{"gm:` + testNadiaConv + `":{"ts":"2026-01-15T09:05:00Z","vus":["gm:msg-n1","gm:msg-n2"],"non_lu":true,"dernier_id":"msg-n2"},"gm:` + testGroupConv + `":{"ts":"2026-01-15T08:10:00Z","vus":["gm:msg-g1"],"non_lu":false,"dernier_id":"msg-g1"},"gm:bad":"corrupt","gm:nil":null}`)
	col, err := conn.Collect(ctx, core.CollectRequest{Cursors: core.ConnectorCursors{"chats": corrupt}})
	if err != nil {
		t.Fatalf("collect with one corrupted cursor failed: %v", err)
	}
	if col.FirstPass || len(col.Messages) != 1 || col.Messages[0].Ref != "gm:msg-n3" {
		t.Fatalf("expected incremental pass with valid cursors kept, got %+v", col)
	}
	if bridge.count("/chats/"+testGroupConv+"/messages") != 0 {
		t.Fatalf("unchanged group chat should keep its cursor and skip message fetch: %v", bridge.seen)
	}
}
