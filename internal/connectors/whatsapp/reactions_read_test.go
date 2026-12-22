// Pure unit tests for GOWA reaction parsing, and collection integration with synthetic fixtures.

package whatsapp

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func reactionMessage(chat, sender, id, at string, reactions []any) map[string]any {
	raw := map[string]any{
		"id":         id,
		"chat_jid":   chat,
		"sender_jid": sender,
		"content":    "Hello",
		"timestamp":  at,
		"is_from_me": false,
	}
	if len(reactions) > 0 {
		raw["reactions"] = reactions
	}
	return raw
}

func reactionEntry(emoji, senderJID string, fromOwner bool) any {
	return map[string]any{
		"emoji":               emoji,
		"sender_jid":          senderJID,
		"is_from_me":          fromOwner,
		"timestamp":           "2026-01-15T09:01:00Z",
		"sender_display_name": "Someone",
	}
}

func TestParseReactionsNilAndNonArray(t *testing.T) {
	for _, raw := range []any{nil, "reactions", 42, map[string]any{"emoji": "👍"}} {
		if got := parseReactions(raw); got != nil {
			t.Errorf("parseReactions(%v) = %v, want nil", raw, got)
		}
	}
}

func TestParseReactionsEmptyAndAllInvalid(t *testing.T) {
	for _, raw := range []any{[]any{}, []any{"👍", 42, nil}, []any{map[string]any{"sender_jid": testNadiaJID}}} {
		if got := parseReactions(raw); got != nil {
			t.Errorf("parseReactions(%v) = %v, want nil", raw, got)
		}
	}
}

func TestParseReactionsSingle(t *testing.T) {
	got := parseReactions([]any{reactionEntry("👍", testNadiaJID, false)})
	if len(got) != 1 {
		t.Fatalf("got %d reactions, want 1: %+v", len(got), got)
	}
	r := got[0]
	if r.Reaction != "👍" || r.AccountID != "wa:"+testNadiaJID || r.Name != "Someone" || r.At != "2026-01-15T09:01:00Z" || r.FromOwner {
		t.Errorf("single reaction = %+v", r)
	}
}

func TestParseReactionsMultiple(t *testing.T) {
	got := parseReactions([]any{reactionEntry("❤️", testNadiaJID, false), reactionEntry("👍", testOwnerJID, true)})
	if len(got) != 2 {
		t.Fatalf("got %d reactions, want 2: %+v", len(got), got)
	}
	if got[0].Reaction != "❤️" || got[0].FromOwner || got[1].Reaction != "👍" || !got[1].FromOwner {
		t.Errorf("multiple reactions = %+v", got)
	}
}

func TestParseReactionsOwnerVsContactAttribution(t *testing.T) {
	owner := parseReactions([]any{reactionEntry("👍", testOwnerJID, true)})
	contact := parseReactions([]any{reactionEntry("👍", testNadiaJID, false)})
	if len(owner) != 1 || !owner[0].FromOwner || owner[0].AccountID != "wa:"+testOwnerJID {
		t.Errorf("owner reaction = %+v", owner)
	}
	if len(contact) != 1 || contact[0].FromOwner || contact[0].AccountID != "wa:"+testNadiaJID {
		t.Errorf("contact reaction = %+v", contact)
	}
}

func TestParseReactionMissingSenderSkipped(t *testing.T) {
	got := parseReactions([]any{
		reactionEntry("🎉", "", false),
		reactionEntry("👍", testNadiaJID, false),
	})
	if len(got) != 1 || got[0].Reaction != "👍" || got[0].AccountID != "wa:"+testNadiaJID {
		t.Errorf("expected one valid reaction, got %+v", got)
	}
}

func TestParseReactionMissingTimestampAllowed(t *testing.T) {
	got := parseReactions([]any{map[string]any{"emoji": "🎉", "sender_jid": testNadiaJID}})
	if len(got) != 1 || got[0].Reaction != "🎉" || got[0].AccountID != "wa:"+testNadiaJID || got[0].At != "" {
		t.Errorf("reaction without timestamp = %+v", got)
	}
}

func TestParseReactionDeviceSuffixStripped(t *testing.T) {
	got := parseReactions([]any{reactionEntry("👍", "33639980002:4@s.whatsapp.net", false)})
	if len(got) != 1 || got[0].AccountID != "wa:"+testNadiaJID {
		t.Errorf("device suffix not stripped = %+v", got)
	}
}

func TestParseReactionOpaqueLidPreserved(t *testing.T) {
	lid := "12345@lid"
	got := parseReactions([]any{reactionEntry("👍", lid, false)})
	if len(got) != 1 || got[0].AccountID != "wa:"+lid {
		t.Errorf("@lid not preserved = %+v", got)
	}
}

func TestParseMessageReactionsIntegration(t *testing.T) {
	raw := reactionMessage(testNadiaJID, testNadiaJID, "W1", "2026-01-15T09:00:00Z", []any{
		reactionEntry("👍", testOwnerJID, true),
		reactionEntry("❤️", testNadiaJID, false),
	})
	msg, ok := parseMessage(raw, testNadiaJID)
	if !ok {
		t.Fatal("parseMessage failed")
	}
	if len(msg.Reactions) != 2 {
		t.Fatalf("got %d reactions, want 2: %+v", len(msg.Reactions), msg.Reactions)
	}
	if msg.Reactions[0].Reaction != "👍" || !msg.Reactions[0].FromOwner || msg.Reactions[0].Name != "Someone" {
		t.Errorf("reaction 0 = %+v", msg.Reactions[0])
	}
	if msg.Reactions[1].Reaction != "❤️" || msg.Reactions[1].FromOwner {
		t.Errorf("reaction 1 = %+v", msg.Reactions[1])
	}
}

func TestParseMessageNoReactionsUnchanged(t *testing.T) {
	for _, raw := range []map[string]any{
		reactionMessage(testNadiaJID, testNadiaJID, "W1", "2026-01-15T09:00:00Z", nil),
		reactionMessage(testNadiaJID, testNadiaJID, "W2", "2026-01-15T09:00:00Z", []any{}),
		reactionMessage(testNadiaJID, testNadiaJID, "W3", "2026-01-15T09:00:00Z", []any{map[string]any{"sender_jid": testNadiaJID}}),
	} {
		msg, ok := parseMessage(raw, testNadiaJID)
		if !ok {
			t.Fatal("parseMessage failed")
		}
		if msg.Reactions != nil {
			t.Errorf("expected nil reactions, got %+v", msg.Reactions)
		}
	}
}

func TestParseReactionsSkipsInvalidKeepsValid(t *testing.T) {
	got := parseReactions([]any{
		"👍",
		42,
		nil,
		map[string]any{"sender_jid": testNadiaJID},
		reactionEntry("👍", testOwnerJID, true),
	})
	if len(got) != 1 || got[0].Reaction != "👍" || !got[0].FromOwner {
		t.Errorf("expected one valid reaction, got %+v", got)
	}
}

func collectWith(t *testing.T, rt http.RoundTripper, req core.CollectRequest) core.Collection {
	t.Helper()
	c, err := openWithTransport(t, baseSettings(), withLoggedIn(rt.RoundTrip), contracttest.NoConfig{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	col, err := c.Collect(context.Background(), req)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	return col
}

func jsonReactionsResponse(msgs []map[string]any) *http.Response {
	payload := map[string]any{
		"results": map[string]any{
			"data": msgs,
			"pagination": map[string]any{
				"limit":  100,
				"offset": 0,
				"total":  len(msgs),
			},
		},
	}
	return jsonHTTPResponse(200, payload)
}

func TestCollectReactionsInline(t *testing.T) {
	chats := []map[string]any{{"jid": testNadiaJID, "name": "Nadia Essai"}}
	msgs := []map[string]any{reactionMessage(testNadiaJID, testNadiaJID, "W1", "2026-01-15T09:00:00Z", []any{
		reactionEntry("👍", testOwnerJID, true),
	})}
	calls := 0
	rt := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		switch req.URL.EscapedPath() {
		case "/chats":
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": chats}}), nil
		case "/chat/33639980002%40s.whatsapp.net/messages":
			return jsonReactionsResponse(msgs), nil
		default:
			t.Fatalf("unexpected call %s", req.URL.EscapedPath())
			return nil, http.ErrNoCookie
		}
	})
	col := collectWith(t, rt, core.CollectRequest{
		Scope:   core.CollectAll,
		Cursors: core.ConnectorCursors{"chats": json.RawMessage(`{}`)},
	})
	if len(col.Messages) != 1 {
		t.Fatalf("got %d messages, want 1", len(col.Messages))
	}
	if len(col.Messages[0].Reactions) != 1 || col.Messages[0].Reactions[0].Reaction != "👍" {
		t.Errorf("message reactions = %+v", col.Messages[0].Reactions)
	}
	if calls != 2 {
		t.Errorf("expected 2 calls (chats + messages), got %d", calls)
	}
}

func TestCollectReactionsReread(t *testing.T) {
	chats := []map[string]any{{"jid": testNadiaJID, "name": "Nadia Essai"}}
	msgs := []map[string]any{reactionMessage(testNadiaJID, testNadiaJID, "W1", "2026-01-15T09:00:00Z", nil)}
	calls := 0
	rt := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		switch req.URL.EscapedPath() {
		case "/chats":
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": chats}}), nil
		case "/chat/33639980002%40s.whatsapp.net/messages":
			return jsonReactionsResponse(msgs), nil
		default:
			t.Fatalf("unexpected call %s", req.URL.EscapedPath())
			return nil, http.ErrNoCookie
		}
	})
	ref := "wa:" + testNadiaJID
	col := collectWith(t, rt, core.CollectRequest{
		Scope:         core.CollectAll,
		ReactionChats: []string{ref},
		Cursors:       core.ConnectorCursors{"chats": json.RawMessage(`{}`)},
	})
	if len(col.Reactions) != 1 {
		t.Fatalf("got %d reactions entries, want 1: %+v", len(col.Reactions), col.Reactions)
	}
	entry := col.Reactions[0]
	if entry.ChannelRef != ref || entry.MessageRef != "wa:W1" {
		t.Errorf("reaction entry = %+v", entry)
	}
	if len(entry.Reactions) != 0 {
		t.Errorf("expected cleared reactions (no reactions on message), got %+v", entry.Reactions)
	}
	if calls != 3 {
		t.Errorf("expected 3 calls (chats + messages + reread), got %d", calls)
	}
}

func TestCollectNoReactionChatsNoExtraCalls(t *testing.T) {
	chats := []map[string]any{{"jid": testNadiaJID, "name": "Nadia Essai"}}
	msgs := []map[string]any{reactionMessage(testNadiaJID, testNadiaJID, "W1", "2026-01-15T09:00:00Z", nil)}
	calls := 0
	rt := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		switch req.URL.EscapedPath() {
		case "/chats":
			return jsonHTTPResponse(200, map[string]any{"results": map[string]any{"data": chats}}), nil
		case "/chat/33639980002%40s.whatsapp.net/messages":
			return jsonReactionsResponse(msgs), nil
		default:
			t.Fatalf("unexpected call %s", req.URL.EscapedPath())
			return nil, http.ErrNoCookie
		}
	})
	col := collectWith(t, rt, core.CollectRequest{
		Scope:   core.CollectAll,
		Cursors: core.ConnectorCursors{"chats": json.RawMessage(`{}`)},
	})
	if len(col.Reactions) != 0 {
		t.Errorf("expected no reactions entries, got %+v", col.Reactions)
	}
	if calls != 2 {
		t.Errorf("expected exactly 2 calls, got %d", calls)
	}
}
