package m365

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func decoded[T any](t *testing.T, source string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(source), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestAChatMessageIsNormalized(t *testing.T) {
	message := decoded[graphChatMessage](t, `{"id":"m1","createdDateTime":"2026-10-16T09:59:04.123Z","messageType":"message",
		"subject":null,"replyToId":"m0","from":{"application":null,"user":{"id":"other-1","displayName":"Alex"}},
		"body":{"contentType":"html","content":"<p>Hello&nbsp;&amp; thanks</p><img src=\"https://graph.microsoft.com/v1.0/chats/c/messages/m1/hostedContents/aWQ9MQ==/$value\" alt=\"x\"><img src=\"https://example.com/logo.png\"><img src='x/hostedContents/aWQ9MQ==/$value'>"},
		"attachments":[{"id":"p1","name":"plan.pdf","contentType":"reference","contentUrl":"https://example.com/plan.pdf"},{"id":"p2","name":null,"contentType":"messageReference"}],
		"mentions":[{"id":0,"mentioned":{"user":{"id":"owner-1"}}}],
		"reactions":[{"reactionType":"like","createdDateTime":"2026-10-20T09:00:00.123Z","user":{"application":null,"user":{"id":"owner-1","displayName":"Owner"}}},{"reactionType":"👍","user":{"user":null}}]}`).
		message(theOwner, "chat", "")
	for _, problem := range contracttest.NormalizationProblems(message) {
		t.Error(problem)
	}
	if message.ChannelRef != "chat" || message.ReplyToRef != "m0" || message.Author != (core.SourcePerson{Name: "Alex", AccountID: "other-1"}) ||
		message.FromOwner || message.ReceivedAt != "2026-10-16T09:59:04Z" || message.Body != "Hello & thanks\n[image 1] [image 1]" {
		t.Errorf("got %+v", message)
	}
	if !message.HasAttachments || !slices.Equal(message.Attachments, []core.SourceFile{{ID: "p1", Name: "plan.pdf", Type: "reference"}}) ||
		!slices.Equal(message.Images, []core.SourceFile{{ID: "aWQ9MQ==", Name: "image-1"}}) {
		t.Errorf("files %+v, images %+v", message.Attachments, message.Images)
	}
	if message.MentionsOwner == nil || !*message.MentionsOwner || !slices.Equal(message.Reactions,
		[]core.SourceReaction{{Reaction: "👍", AccountID: "owner-1", Name: "Owner", At: "2026-10-20T09:00:00Z", FromOwner: true}}) {
		t.Errorf("mention %v, reactions %+v", message.MentionsOwner, message.Reactions)
	}
}

func TestAPreviewDoesNotTellWhatItDoesNotHold(t *testing.T) {
	preview := decoded[graphChatMessage](t, `{"id":"m1","createdDateTime":"2026-10-16T09:59:04Z","from":null,"body":null}`).message(theOwner, "c", "")
	if preview.MentionsOwner != nil || preview.Reactions != nil || preview.Author != (core.SourcePerson{}) || preview.FromOwner {
		t.Errorf("got %+v", preview)
	}
	read := decoded[graphChatMessage](t, `{"id":"m1","mentions":[],"reactions":[],"from":{"application":{"id":"app","displayName":"Bot"}}}`).message(theOwner, "c", "root")
	if read.MentionsOwner == nil || *read.MentionsOwner || read.Reactions == nil || read.AuthorAppID != "app" || read.Author.Name != "Bot" || read.ReplyToRef != "root" {
		t.Errorf("got %+v", read)
	}
}

func TestOnlyWhatSomebodyWroteIsGiven(t *testing.T) {
	messages := decoded[[]graphChatMessage](t, `[{"id":"a","messageType":"systemEventMessage"},{"id":"b","deletedDateTime":"2026-10-16T10:00:00Z"},
		{"id":"c","isDeleted":true},{"id":"d"},{"id":"e","messageType":"message"}]`)
	expectRefs(t, normalized(messages, theOwner, "c"), "d", "e")
}

func TestAChatIsNormalized(t *testing.T) {
	const members = `[{"displayName":"Owner","email":"Owner@Example.com","userId":"owner-1","tenantId":"org-a"},
		{"displayName":"Alex","email":"alex@example.com","userId":"other-1","tenantId":"org-a"},{"email":"robin@example.net","userId":"other-2","tenantId":"org-b"}]`
	for source, want := range map[string]struct{ kind, title string }{
		`{"id":"19:x","chatType":"oneOnOne","members":` + members + `}`:                       {core.ChannelTypeChat1a1, "Alex & robin@example.net"},
		`{"id":"19:y","chatType":"meeting","topic":"Weekly point","members":` + members + `}`: {core.ChannelTypeGroupChat, "Weekly point"},
		`{"id":"48:notes","chatType":"unknownFutureValue"}`:                                   {core.ChannelNotes, ""},
	} {
		channel := decoded[graphChat](t, source).channel(theOwner)
		if channel.Type != want.kind || channel.Title != want.title {
			t.Errorf("%s: got %+v", source, channel)
		}
		if len(channel.Members) == 3 && (channel.Members[1].MailUncertain || !channel.Members[2].MailUncertain) {
			t.Errorf("the address of another organization is told certain: %+v", channel.Members)
		}
	}
	if without := people(decoded[[]graphMember](t, members)[1:], theOwner); without[0].MailUncertain || without[1].MailUncertain {
		t.Error("the organization of the owner is not known here")
	}
}

func TestAChatCursorIsTheOneOfPython(t *testing.T) {
	const row = `{"z":["2026-11-02T10:00:00.5Z","1"],"a":["2026-11-02T10:00:00Z",null,{"depuis":"2026-11-01T10:00:00Z","avant":"2026-11-02T09:00:00Z"}]}`
	cursors := core.ConnectorCursors{cursorChats: []byte(row[:len(row)-1] + `,"bad":"x"}`)}
	read, stored := cursor[orderedMap[chatCursor]](cursors, cursorChats)
	if !stored || !slices.Equal(read.refs, []string{"z", "a"}) || read.values["a"].gap == nil {
		t.Fatalf("got %+v", read)
	}
	if err := setCursor(cursors, cursorChats, &read); err != nil {
		t.Fatal(err)
	}
	expectCursor(t, cursors, cursorChats, row)
}

func TestAGapAlwaysEnds(t *testing.T) {
	gap := chatGap{Since: "2026-11-02T10:00:00Z", Before: "2026-11-02T10:00:06Z"}
	same := []graphChatMessage{{CreatedAt: gap.Before}, {CreatedAt: gap.Before}}
	if left := gap.after(same, false); left == nil || left.Before != "2026-11-02T10:00:05.999Z" || left.Since != gap.Since {
		t.Errorf("got %+v", left)
	}
	if left := gap.after(nil, false); left == nil || *left != gap {
		t.Errorf("nothing was read, and the gap is %+v", left)
	}
	if gap.after(same, true) != nil {
		t.Error("a gap read whole is still there")
	}
}
