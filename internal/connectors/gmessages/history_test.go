// Offline unit tests of the historical backfill of the Google Messages adapter: the conversations of the inbox and of
// the archive, the pages of messages with their resume cursor, the collection bound of a conversation and the refusals.
// The transport is an in-memory stub: no network, no database.

package gmessages

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const testUnlistedConv = "conv-unlisted"

func openHistory(t *testing.T, stub stubRoundTripper) *Connector {
	t.Helper()
	c, err := openWithTransport(t, baseSettings(), stub, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGMessagesHistoryListsInboxAndArchive(t *testing.T) {
	nadia := chatPayload(testNadiaConv, "Nadia Essai", nil, "m1", testFirstStamp,
		owner(), person("p-nadia", testNadiaTel, "Nadia Essai"))
	deleted := chatPayload("conv-deleted", "Gone", nil, "m9", testFirstStamp, person("p-x", testClaireTel, "Claire"))
	deleted["status"] = "deleted"
	family := chatPayload(testGroupConv, "Family", nil, "m2", "2026-01-14T10:00:00Z",
		owner(), person("p-claire", testClaireTel, "Claire"))
	c := openHistory(t, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.EscapedPath() != "/chats" {
			return nil, errors.New("unexpected path " + req.URL.EscapedPath())
		}
		switch req.URL.Query().Get("folder") {
		case "inbox":
			return jsonResponse(200, listBody([]map[string]any{nadia, deleted}, false, "")), nil
		case "archive":
			return jsonResponse(200, listBody([]map[string]any{nadia, family}, false, "")), nil
		}
		return nil, errors.New("unexpected folder")
	}))
	out, truncated, err := c.ListHistoryChats(context.Background())
	if err != nil || truncated {
		t.Fatalf("list: truncated=%v err=%v", truncated, err)
	}
	if len(out) != 2 {
		t.Fatalf("want 2 conversations (the deleted one and the repeated one left out), got %d", len(out))
	}
	if out[0].Channel.Ref != "gm:"+testNadiaConv {
		t.Fatalf("first conversation = %q", out[0].Channel.Ref)
	}
	if members := out[0].Channel.Members; len(members) == 0 || members[0].MessagingID != "gm:"+testOwnerTel {
		t.Fatalf("the owner must come first among the members: %+v", members)
	}
	if out[0].Preview != testFirstStamp {
		t.Fatalf("preview = %q", out[0].Preview)
	}
	if out[1].Channel.Ref != "gm:"+testGroupConv {
		t.Fatalf("second conversation = %q", out[1].Channel.Ref)
	}
}

func TestGMessagesHistoryListingIsCut(t *testing.T) {
	calls := 0
	c := openHistory(t, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("folder") == "archive" {
			return jsonResponse(200, listBody([]map[string]any{}, false, "")), nil
		}
		calls++
		next := "c" + strconv.Itoa(calls)
		return jsonResponse(200, listBody([]map[string]any{
			chatPayload(testNadiaConv, "Nadia Essai", nil, "m1", testFirstStamp, person("p-nadia", testNadiaTel, "Nadia")),
		}, true, next)), nil
	}))
	_, truncated, err := c.ListHistoryChats(context.Background())
	if err != nil || !truncated {
		t.Fatalf("a listing past the page bound must be cut: truncated=%v err=%v", truncated, err)
	}
	if calls != historyChatPages {
		t.Fatalf("inbox pages = %d, want the page bound %d", calls, historyChatPages)
	}
}

func TestGMessagesHistoryPageAndResumeCursor(t *testing.T) {
	var cursors []string
	metaReads := 0
	c := openHistory(t, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		path := req.URL.EscapedPath()
		if path == "/chats" {
			return jsonResponse(200, listBody([]map[string]any{
				chatPayload(testNadiaConv, "Nadia Essai", nil, "m1", testFirstStamp,
					owner(), person("p-nadia", testNadiaTel, "Nadia Essai")),
			}, false, "")), nil
		}
		if path == "/chats/"+testNadiaConv {
			metaReads++
		}
		cursors = append(cursors, req.URL.Query().Get("cursor"))
		if path == "/chats/"+testNadiaConv+"/messages" {
			deleted := messagePayload("m-del", testNadiaConv, "2026-01-15T10:30:00Z", "x", "p-nadia", testNadiaTel, false)
			deleted["is_deleted"] = true
			return jsonResponse(200, listBody([]map[string]any{
				messagePayload("m-a", testNadiaConv, "2026-01-15T10:00:00Z", "Two", "p-nadia", testNadiaTel, false),
				deleted,
				messagePayload("m-b", testNadiaConv, "2026-01-15T09:00:00Z", "One", "p-nadia", testNadiaTel, false),
			}, true, "p2")), nil
		}
		return jsonResponse(200, listBody([]map[string]any{
			messagePayload("m-c", testUnlistedConv, "2026-01-14T08:00:00Z", "Old", "p-nadia", testNadiaTel, false),
		}, false, "")), nil
	}))
	ctx := context.Background()
	if _, _, err := c.ListHistoryChats(ctx); err != nil {
		t.Fatal(err)
	}
	first, err := c.PageHistoryChat(ctx, "gm:"+testNadiaConv, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Messages) != 2 || first.Messages[0].Ref != "gm:m-a" || first.Messages[1].Ref != "gm:m-b" {
		t.Fatalf("messages kept in the bridge order, the deleted one left out: %+v", first.Messages)
	}
	if first.Next != "p2" || first.Oldest != "2026-01-15T09:00:00Z" {
		t.Fatalf("next = %q, oldest = %q", first.Next, first.Oldest)
	}
	if metaReads != 0 {
		t.Fatalf("a listed conversation must not be read again, got %d metadata reads", metaReads)
	}
	resumed, err := c.PageHistoryChat(ctx, "gm:"+testUnlistedConv, "p2", "")
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Next != "" || len(resumed.Messages) != 1 {
		t.Fatalf("resumed page: next = %q, messages = %d", resumed.Next, len(resumed.Messages))
	}
	if last := cursors[len(cursors)-1]; last != "p2" {
		t.Fatalf("the resume must send its cursor, sent %q", last)
	}
	if metaReads != 0 {
		t.Fatalf("a resume reads no conversation metadata, got %d reads", metaReads)
	}
}

func TestGMessagesHistoryPageRefusals(t *testing.T) {
	calls := 0
	c := openHistory(t, stubRoundTripper(func(*http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(500, map[string]any{"ok": false}), nil
	}))
	ctx := context.Background()
	if _, err := c.PageHistoryChat(ctx, "+33639980002", "", ""); err == nil || calls != 0 {
		t.Fatalf("a phone number is no conversation: err=%v calls=%d", err, calls)
	}
	if _, err := c.PageHistoryChat(ctx, "gm:"+testNadiaConv, "p2", ""); err == nil {
		t.Fatal("a failing page must fail the read, not come back empty")
	}
}

func TestGMessagesHistoryCollectionBound(t *testing.T) {
	c := openHistory(t, stubRoundTripper(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("no call expected")
	}))
	known := core.ConnectorCursors{
		"chats": json.RawMessage(`{"gm:` + testNadiaConv + `":{"ts":"2026-01-15T08:00:00Z"}}`),
	}
	cases := []struct {
		name    string
		cursors core.ConnectorCursors
		kind    string
		ref     string
		seeded  bool
		bound   string
	}{
		{"no chats cursor", core.ConnectorCursors{}, "chat", "gm:" + testNadiaConv, false, ""},
		{"mail source", known, "mails", "", false, ""},
		{"known conversation", known, "chat", "gm:" + testNadiaConv, true, "2026-01-15T08:00:00Z"},
		{"unknown conversation, one hour before the latest", known, "chat", "gm:" + testGroupConv, true, "2026-01-15T07:00:00Z"},
		{"empty chats map", core.ConnectorCursors{"chats": json.RawMessage(`{}`)}, "chat", "gm:" + testGroupConv, true, ""},
	}
	for _, tc := range cases {
		seeded, bound := c.HistoryCollectionBound(tc.cursors, tc.kind, tc.ref)
		if seeded != tc.seeded || bound != tc.bound {
			t.Errorf("%s: got (%v, %q), want (%v, %q)", tc.name, seeded, bound, tc.seeded, tc.bound)
		}
	}
}
