// The tests of edit detection: what marks a message edited, and how an edit of an already-collected message reaches the
// chats and the team channels again, cursors staying readable as they were.

package m365

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// editedAtOf is the edit instant a collected message carries, "" when it was not edited.
func editedAtOf(messages []core.SourceMessage, ref string) string {
	for _, message := range messages {
		if message.Ref == ref {
			return message.EditedAt
		}
	}
	return ""
}

func TestAMessageEditSetsEditedAt(t *testing.T) {
	edited := graphChatMessage{ID: "m1", CreatedAt: "2026-12-05T10:00:00Z", ModifiedAt: "2026-12-07T11:30:00Z"}
	if got := edited.message(core.SourceAccount{}, "c", "").EditedAt; got != "2026-12-07T11:30:00Z" {
		t.Errorf("EditedAt = %q, want the edit instant", got)
	}
	for name, plain := range map[string]graphChatMessage{
		"never modified":     {ID: "m1", CreatedAt: "2026-12-05T10:00:00Z"},
		"modified at birth":  {ID: "m1", CreatedAt: "2026-12-05T10:00:00Z", ModifiedAt: "2026-12-05T10:00:00Z"},
		"modified before it": {ID: "m1", CreatedAt: "2026-12-05T10:00:00Z", ModifiedAt: "2026-12-05T09:00:00Z"},
	} {
		if got := plain.message(core.SourceAccount{}, "c", "").EditedAt; got != "" {
			t.Errorf("%s: EditedAt = %q, want none", name, got)
		}
	}
}

func TestTheEditOfTheLastMessageMovesAChat(t *testing.T) {
	provider := &teams{answers: map[string]reply{
		chatList: list(`{"id":"c","chatType":"group","lastMessagePreview":` +
			post("3", "2026-11-02T09:00:00Z", `"lastModifiedDateTime":"2026-11-02T11:00:00Z"`) + `}`),
		chatMessages("c", defaultChatLimit): list(
			post("3", "2026-11-02T09:00:00Z", `"lastModifiedDateTime":"2026-11-02T11:00:00Z"`),
			post("2", "2026-11-02T08:30:00Z"),
			post("1", "2026-11-02T08:00:00Z"))}}
	cursors := cursorsOf(t, `{"chats":{"c":["2026-11-02T10:00:00Z","3"]}}`)
	found, _, err := readSection(t, provider, core.CollectRequest{Cursors: cursors}, collectChats)
	if err != nil {
		t.Fatal(err)
	}
	expectRefs(t, found.Messages, "3")
	if got := editedAtOf(found.Messages, "3"); got != "2026-11-02T11:00:00Z" {
		t.Errorf("EditedAt = %q, want the edit instant", got)
	}
	expectCursor(t, found.Cursors, cursorChats, `{"c":["2026-11-02T11:00:00Z","3"]}`)

	// The chat has settled: nothing is read again, and the cursor does not move.
	still, _, err := readSection(t, provider, core.CollectRequest{Cursors: found.Cursors}, collectChats)
	if err != nil {
		t.Fatal(err)
	}
	expectRefs(t, still.Messages)
	expectCursor(t, still.Cursors, cursorChats, `{"c":["2026-11-02T11:00:00Z","3"]}`)
}

func TestAnEditOfAnOlderMessageIsGivenWithTheNewOnes(t *testing.T) {
	provider := &teams{answers: map[string]reply{
		chatList: list(`{"id":"c","chatType":"group","lastMessagePreview":` + post("4", "2026-11-02T10:30:00Z") + `}`),
		chatMessages("c", defaultChatLimit): list(
			post("4", "2026-11-02T10:30:00Z"),
			post("3", "2026-11-02T09:00:00Z", `"lastModifiedDateTime":"2026-11-02T10:20:00Z"`),
			post("2", "2026-11-02T08:30:00Z"))}}
	found, _, err := readSection(t, provider, core.CollectRequest{
		Cursors: cursorsOf(t, `{"chats":{"c":["2026-11-02T10:00:00Z","3"]}}`)}, collectChats)
	if err != nil {
		t.Fatal(err)
	}
	// The edited message, created before the cursor, is given again with the new one, the oldest first.
	expectRefs(t, found.Messages, "3", "4")
	if got := editedAtOf(found.Messages, "3"); got != "2026-11-02T10:20:00Z" {
		t.Errorf("EditedAt = %q, want the edit instant", got)
	}
	if got := editedAtOf(found.Messages, "4"); got != "" {
		t.Errorf("the new message carries an edit: %q", got)
	}
	expectCursor(t, found.Cursors, cursorChats, `{"c":["2026-11-02T10:30:00Z","4"]}`)
}

func TestAnEditedRootOfAChannelIsGivenAgain(t *testing.T) {
	const edit = "2026-12-07T11:30:00Z"
	provider := &teams{answers: map[string]reply{
		joinedList:                   list(named("t1", "Core")),
		"/teams/t1/channels":         list(named("c1", "General")),
		channelPosts("t1", "c1"):     list(post("m1", "2026-12-05T10:00:00Z", `"lastModifiedDateTime":"`+edit+`"`)),
		replyPosts("t1", "c1", "m1"): list(post("r1", "2026-12-05T11:00:00Z", `"replyToId":"m1"`))}}
	stored := `{"chats":{},"canaux_equipe":{"t1/c1":["2026-12-05T11:00:00Z","r1"]}}` //nolint:misspell // stored name, shared with Python
	read := sweep(t, provider, stored, nil)
	expectRefs(t, read.Messages, "m1")
	if got := editedAtOf(read.Messages, "m1"); got != edit {
		t.Errorf("EditedAt = %q, want the edit instant", got)
	}
	expectCursor(t, read.Cursors, cursorTeams, `{"t1/c1":["`+edit+`","m1"]}`)

	// The channel has settled: the root edit is not given again.
	settled := `{"chats":{},"canaux_equipe":` + string(read.Cursors[cursorTeams]) + `}` //nolint:misspell // stored name, shared with Python
	still := sweep(t, provider, settled, nil)
	expectRefs(t, still.Messages)
	expectCursor(t, still.Cursors, cursorTeams, `{"t1/c1":["`+edit+`","m1"]}`)
}

func TestAnEditedReplyOfAChannelIsGivenAgain(t *testing.T) {
	const edit = "2026-12-07T11:40:00Z"
	provider := &teams{answers: map[string]reply{
		joinedList:           list(named("t1", "Core")),
		"/teams/t1/channels": list(named("c1", "General")),
		channelPosts("t1", "c1"): list(post("m1", "2026-12-05T10:00:00Z",
			`"lastModifiedDateTime":"2026-12-07T11:30:00Z"`)),
		replyPosts("t1", "c1", "m1"): list(
			post("r2", "2026-12-05T11:00:00Z", `"replyToId":"m1","lastModifiedDateTime":"`+edit+`"`),
			post("r1", "2026-12-05T10:30:00Z", `"replyToId":"m1"`))}}
	stored := `{"chats":{},"canaux_equipe":{"t1/c1":["2026-12-05T11:00:00Z","r1"]}}` //nolint:misspell // stored name, shared with Python
	read := sweep(t, provider, stored, nil)
	// The reply edit is given; the root, only moved by its replies, is not.
	expectRefs(t, read.Messages, "r2")
	if got := editedAtOf(read.Messages, "r2"); got != edit {
		t.Errorf("EditedAt = %q, want the edit instant", got)
	}
	expectCursor(t, read.Cursors, cursorTeams, `{"t1/c1":["`+edit+`","r2"]}`)
}

func TestAnUnchangedChannelStaysStill(t *testing.T) {
	provider := &teams{answers: map[string]reply{
		joinedList:                   list(named("t1", "Core")),
		"/teams/t1/channels":         list(named("c1", "General")),
		channelPosts("t1", "c1"):     list(post("m1", "2026-12-05T10:00:00Z")),
		replyPosts("t1", "c1", "m1"): list(post("r1", "2026-12-05T11:00:00Z", `"replyToId":"m1"`))}}
	stored := `{"chats":{},"canaux_equipe":{"t1/c1":["2026-12-05T11:00:00Z","r1"]}}` //nolint:misspell // stored name, shared with Python
	read := sweep(t, provider, stored, nil)
	expectRefs(t, read.Messages)
	expectCursor(t, read.Cursors, cursorTeams, `{"t1/c1":["2026-12-05T11:00:00Z","r1"]}`)
}

func TestEditedSinceAndLastActivity(t *testing.T) {
	edited := graphChatMessage{CreatedAt: "2026-10-16T09:00:00Z", ModifiedAt: "2026-10-16T10:00:00Z"}
	if !editedSince(edited) || lastActivity(edited) != "2026-10-16T10:00:00Z" {
		t.Error("an edited message is not told apart")
	}
	for name, plain := range map[string]graphChatMessage{
		"never modified":     {CreatedAt: "2026-10-16T10:00:00Z"},
		"modified at birth":  {CreatedAt: "2026-10-16T10:00:00Z", ModifiedAt: "2026-10-16T10:00:00Z"},
		"modified before it": {CreatedAt: "2026-10-16T10:00:00Z", ModifiedAt: "2026-10-16T09:00:00Z"},
	} {
		if editedSince(plain) || lastActivity(plain) != "2026-10-16T10:00:00Z" {
			t.Errorf("%s: told edited", name)
		}
	}
	if got := newestActivity([]graphChatMessage{edited, {CreatedAt: "2026-10-16T08:00:00Z"}}); got != "2026-10-16T10:00:00Z" {
		t.Errorf("newestActivity = %q", got)
	}
	if got := newestActivity(nil); got != "" {
		t.Errorf("newestActivity of none = %q", got)
	}
}
