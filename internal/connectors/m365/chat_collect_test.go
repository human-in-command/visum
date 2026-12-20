package m365

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// readLongChat runs the section of the chats, and adds what it read to seen.
func readLongChat(t *testing.T, chat *longChat, cursors core.ConnectorCursors, seen map[string]bool) core.Collection {
	t.Helper()
	found, _, err := readSection(t, chat, core.CollectRequest{Cursors: cursors}, collectChats)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range refsOf(found.Messages) {
		seen[ref] = true
	}
	return found
}

func seenBefore(t *testing.T) core.ConnectorCursors {
	t.Helper()
	return cursorsOf(t, `{"chats":{"c":["`+beforeLongChat+`","k"]}}`)
}

func TestALongBacklogIsReadByTheNextPasses(t *testing.T) {
	chat, seen := &longChat{count: 700}, map[string]bool{}
	found := readLongChat(t, chat, seenBefore(t), seen)
	expectCursor(t, found.Cursors, cursorChats, fmt.Sprintf(`{"c":[%q,"699",{"depuis":%q,"avant":%q}]}`,
		longChatAt(699), beforeLongChat, longChatAt(600)))
	expectWarnings(t, found, 1)
	if len(seen) != 100 {
		t.Errorf("%d messages", len(seen))
	}
	whole := fmt.Sprintf(`{"c":[%q,"699"]}`, longChatAt(699))
	for passes := 0; string(found.Cursors[cursorChats]) != whole; passes++ {
		if passes == 5 {
			t.Fatal("the backlog never ends")
		}
		chat.asked = 0
		if found = readLongChat(t, chat, found.Cursors, seen); chat.asked > maxChatPages || len(found.Channels) != 1 {
			t.Errorf("%d requests, %d channels", chat.asked, len(found.Channels))
		}
	}
	if len(seen) != 700 {
		t.Errorf("%d messages were read in all", len(seen))
	}
	chat.asked = 0
	if readLongChat(t, chat, found.Cursors, seen); chat.asked != 0 {
		t.Errorf("%d requests for a chat that did not move", chat.asked)
	}
}

func TestASecondBurstKeepsTheFirstBacklog(t *testing.T) {
	seen := map[string]bool{}
	found := readLongChat(t, &longChat{count: 300}, seenBefore(t), seen)
	for range 6 {
		found = readLongChat(t, &longChat{count: 600}, found.Cursors, seen)
	}
	if len(seen) != 600 {
		t.Errorf("%d messages were read in all", len(seen))
	}
	expectCursor(t, found.Cursors, cursorChats, fmt.Sprintf(`{"c":[%q,"599"]}`, longChatAt(599)))
}

func TestABacklogWaitsOnAFailureAndEndsOnARefusal(t *testing.T) {
	for status, kept := range map[int]bool{http.StatusTooManyRequests: true, http.StatusServiceUnavailable: true,
		http.StatusBadRequest: false, http.StatusForbidden: false, http.StatusNotFound: false} {
		chat := &longChat{count: 300}
		before := readLongChat(t, chat, seenBefore(t), map[string]bool{})
		chat.refuses = status
		after := readLongChat(t, chat, before.Cursors, map[string]bool{})
		want := fmt.Sprintf(`{"c":[%q,"299"]}`, longChatAt(299))
		if kept {
			want = string(before.Cursors[cursorChats])
		}
		expectCursor(t, after.Cursors, cursorChats, want)
		expectWarnings(t, after, 1)
		expectRefs(t, after.Messages)
	}
}

func TestTheBacklogsOfAPassAreBounded(t *testing.T) {
	chat, last := &longChat{count: 2000}, longChatAt(1999)
	rows := []string{}
	for n := range 10 {
		rows = append(rows, fmt.Sprintf(`"c%d":[%q,"1999",{"depuis":%q,"avant":%q}]`, n, last, beforeLongChat, last))
	}
	found := readLongChat(t, chat, cursorsOf(t, `{"chats":{`+strings.Join(rows, ",")+`,"c":["`+last+`","1999"]}}`), map[string]bool{})
	if chat.asked != maxBacklogPages {
		t.Errorf("%d requests", chat.asked)
	}
	next, _ := cursor[orderedMap[chatCursor]](found.Cursors, cursorChats)
	// The chats that were not read come first on the next pass.
	if want := []string{"c4", "c5", "c6", "c7", "c8", "c9", "c", "c0", "c1", "c2", "c3"}; !slices.Equal(next.refs, want) {
		t.Errorf("got %v", next.refs)
	}
}

func TestAFirstPassGivesTheLastMessageOfEachChat(t *testing.T) {
	chat := &longChat{count: 30}
	found, initial, err := readSection(t, chat, core.CollectRequest{}, collectChats)
	if err != nil || !initial || chat.asked != 0 {
		t.Errorf("initial=%t, %d requests, %v", initial, chat.asked, err)
	}
	expectRefs(t, found.Messages, "29")
	found, _, err = readSection(t, chat, core.CollectRequest{WholeChats: true}, collectChats)
	if err != nil || len(found.Messages) != defaultChatLimit {
		t.Errorf("%d messages, %v", len(found.Messages), err)
	}
}

func TestAnUnknownChatGivesItsRecentMessagesAlone(t *testing.T) {
	const newest = "2026-11-02T11:00:00Z"
	provider := &teams{answers: map[string]reply{
		chatList:                              list(`{"id":"new","chatType":"group","lastMessagePreview":` + post("3", newest) + `}`),
		chatMessages("new", defaultChatLimit): list(post("3", newest), post("2", "2026-11-02T09:30:00Z"), post("1", "2026-11-02T08:00:00Z"))}}
	found, _, err := readSection(t, provider, core.CollectRequest{Cursors: cursorsOf(t, `{"chats":{"c":["2026-11-02T10:00:00Z","k"]}}`)}, collectChats)
	if err != nil {
		t.Fatal(err)
	}
	expectRefs(t, found.Messages, "2", "3")

	// It is refused: its preview is given. It fails: its cursor says from where to read it on the next pass.
	for status, want := range map[int]string{
		http.StatusForbidden:          `{"c":["2026-11-02T10:00:00Z","k"],"new":["2026-11-02T11:00:00Z","3"]}`,
		http.StatusServiceUnavailable: `{"c":["2026-11-02T10:00:00Z","k"],"new":["2026-11-02T09:00:00Z",null]}`} {
		provider.answers[chatMessages("new", defaultChatLimit)] = answer(status, ``)
		found, _, err = readSection(t, provider, core.CollectRequest{Cursors: cursorsOf(t, `{"chats":{"c":["2026-11-02T10:00:00Z","k"]}}`)}, collectChats)
		if err != nil {
			t.Fatal(err)
		}
		expectRefs(t, found.Messages, "3")
		expectCursor(t, found.Cursors, cursorChats, want)
		expectWarnings(t, found, 1)
		if marked := strings.Contains(found.Warnings[0], core.UnreadableChatMark+" new"); marked != (status != http.StatusForbidden) {
			t.Errorf("%d: %q", status, found.Warnings)
		}
	}
}

// chatMessages is the address of the last messages of a chat.
func chatMessages(ref string, limit int) string {
	return fmt.Sprintf("/me/chats/%s/messages?$top=%d&$orderby=createdDateTime%%20desc&$select=%s", ref, limit, chatFields)
}

func TestAHotChatIsReadEvenWhenTheListIsStill(t *testing.T) {
	const at = "2026-11-02T10:00:05Z"
	provider := &teams{answers: map[string]reply{
		chatMessages("hot", defaultChatLimit):  list(post("5", at)),
		chatMessages("shut", defaultChatLimit): answer(http.StatusForbidden, ``),
		"/me/chats/hot?$expand=members":        answer(http.StatusOK, `{"id":"hot","chatType":"oneOnOne","topic":"Hot"}`)}}
	found, _, err := readSection(t, provider, core.CollectRequest{HotChats: []string{"hot", "shut", "down"},
		Cursors: cursorsOf(t, `{"chats":{"hot":["2026-11-02T10:00:04Z","4"]}}`)}, collectChats)
	if err != nil {
		t.Fatal(err)
	}
	expectRefs(t, found.Messages, "5")
	expectCursor(t, found.Cursors, cursorChats, `{"hot":["`+at+`","5"]}`)
	expectWarnings(t, found, 2) // the one that is gone, and the count of those that are refused
	if len(found.Channels) != 1 || found.Channels[0].Title != "Hot" {
		t.Errorf("got %+v", found.Channels)
	}
}

func TestAPageShorterThanAskedIsTheLast(t *testing.T) {
	full := []string{}
	for n := range defaultChatLimit {
		full = append(full, post(fmt.Sprint(n), longChatAt(50-n)))
	}
	next := `,"@odata.nextLink":"` + graphRoot + `/next"}`
	page := func(posts []string) reply {
		return answer(http.StatusOK, `{"value":[`+strings.Join(posts, ",")+`]`+next)
	}
	for name, c := range map[string]struct {
		answers  []reply
		asked    int
		messages int
		cut      string
		status   int
	}{
		"a short page":            {[]reply{page(full[:3])}, 1, 3, "", 0},
		"a later page that fails": {[]reply{page(full), answer(http.StatusInternalServerError, ``), answer(http.StatusInternalServerError, ``), answer(http.StatusInternalServerError, ``)}, 4, defaultChatLimit, longChatAt(50 - defaultChatLimit + 1), 0},
		"a later page refused":    {[]reply{page(full), answer(http.StatusForbidden, ``)}, 2, 0, "", http.StatusForbidden},
		"fields that are refused": {[]reply{answer(http.StatusBadRequest, ``), list(full[0])}, 2, 1, "", 0},
	} {
		provider := &microsoft{answers: c.answers}
		run, err := openTeams(t, provider).chatMessages(context.Background(), "c", beforeLongChat, defaultChatLimit)
		if c.status != 0 {
			if failureOf(t, err).Status != c.status {
				t.Errorf("%s: %v", name, err)
			}
		} else if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if len(provider.asked) != c.asked || len(run.messages) != c.messages || run.cut != c.cut || (run.warning != "") != (c.cut != "") {
			t.Errorf("%s: %d requests, %d messages, cut at %q, %q", name, len(provider.asked), len(run.messages), run.cut, run.warning)
		}
	}
}

func TestReactionsAreReadAgain(t *testing.T) {
	provider := &teams{answers: map[string]reply{
		chatMessages("a", reactionMessages):      list(post("2", longChatAt(2), `"reactions":[{"reactionType":"heart","user":{"user":{"id":"owner-1"}}}]`), post("1", longChatAt(1))),
		chatMessages("empty", reactionMessages):  list(),
		chatMessages("shut", reactionMessages):   answer(http.StatusForbidden, ``),
		chatMessages("broken", reactionMessages): answer(http.StatusTooManyRequests, ``, "Retry-After", "60")}}
	found, _, err := readSection(t, provider, core.CollectRequest{ReactionChats: []string{"told", "a", "empty", "gone", "shut", "broken", "later"},
		Cursors: cursorsOf(t, `{"chats":{},"limites_signalees":["m365_reactions_403:told"]}`)}, collectChats) //nolint:misspell // stored name, shared with Python
	if err != nil {
		t.Fatal(err)
	}
	given := []string{}
	for _, one := range found.Reactions {
		given = append(given, fmt.Sprintf("%s/%s:%d", one.ChannelRef, one.MessageRef, len(one.Reactions)))
		if one.Reactions == nil {
			t.Error("reactions that were read and are none are not nil")
		}
	}
	if !slices.Equal(given, []string{"a/1:0", "a/2:1", "empty/:0"}) || !slices.Equal(found.IgnoredReactionChats, []string{"gone"}) {
		t.Errorf("got %v, ignored %v", given, found.IgnoredReactionChats)
	}
	expectRefs(t, found.Messages)
	expectCursor(t, found.Cursors, cursorLimits, `["m365_reactions_403:told","m365_reactions_403:shut"]`)
	expectWarnings(t, found, 3) // the refusal, the 429, and the count of the unreadable ones
	if asked := provider.addresses(); asked[len(asked)-1] != chatMessages("broken", reactionMessages) {
		t.Errorf("the pass insists after a 429: %v", asked)
	}
}

func TestTheNotesAreReadAndResumed(t *testing.T) {
	chat, seen := &longChat{count: 300}, map[string]bool{}
	cursors := cursorsOf(t, `{"notes":{"48:notes":["`+beforeLongChat+`","k"]}}`)
	for range 3 {
		found, initial, err := readSection(t, chat, core.CollectRequest{NoteChats: []string{"48:notes"}, Cursors: cursors}, collectNotes)
		if err != nil || initial || len(found.Channels) != 1 || found.Channels[0].Type != core.ChannelNotes {
			t.Fatalf("initial=%t, %+v, %v", initial, found.Channels, err)
		}
		for _, ref := range refsOf(found.Messages) {
			seen[ref] = true
		}
		cursors = found.Cursors
	}
	if len(seen) != 300 {
		t.Errorf("%d notes were read in all", len(seen))
	}
	expectCursor(t, cursors, cursorNotes, fmt.Sprintf(`{"48:notes":[%q,"299"]}`, longChatAt(299)))

	chat.refuses = http.StatusInternalServerError
	_, _, err := readSection(t, chat, core.CollectRequest{NoteChats: []string{"48:notes"}, Cursors: cursors}, collectNotes)
	failure := failureOf(t, err)
	if failure.Status != http.StatusInternalServerError || !slices.Equal(core.UnreadableChatsIn("notes : "+failure.Error()), []string{"48:notes"}) {
		t.Errorf("got %d %q", failure.Status, failure.Error())
	}
}

func TestReadChatAndItsMembers(t *testing.T) {
	provider := &teams{answers: map[string]reply{
		chatMessages("19:a@x", 2): list(post("2", longChatAt(2)), post("1", longChatAt(1), `"deletedDateTime":"2026-11-02T12:00:00Z"`)),
		"/chats/19:a@x/members":   list(`{"displayName":"Alex","email":"alex@example.com","userId":"other-1"}`)}}
	opened := openTeams(t, provider)
	messages, err := opened.ReadChat(context.Background(), core.ChatQuery{Ref: "19:a@x", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	expectRefs(t, messages, "2")
	members, err := opened.ChatMembers(context.Background(), "19:a@x")
	if err != nil || !slices.Equal(members, []core.SourcePerson{{Name: "Alex", Mail: "alex@example.com", AccountID: "other-1"}}) {
		t.Errorf("got %+v, %v", members, err)
	}
	asked := len(provider.asked)
	for _, blank := range []string{"", "..", " "} {
		_, chatErr := opened.ReadChat(context.Background(), core.ChatQuery{Ref: blank})
		_, membersErr := opened.ChatMembers(context.Background(), blank)
		if chatErr == nil || membersErr == nil || len(provider.asked) != asked {
			t.Errorf("%q is asked to Graph: %v, %v", blank, chatErr, membersErr)
		}
	}
}
