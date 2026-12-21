package m365

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func pagedPosts(prefix, baseAt string, start, count int, extra ...string) []string {
	items := make([]string, 0, count)
	for offset := range count {
		idx := start - offset
		at := instant(baseAt).Add(time.Duration(3600+idx) * time.Second).Format(time.RFC3339)
		items = append(items, post(fmt.Sprintf("%s-%d", prefix, idx), at, extra...))
	}
	return items
}

func replyWithNext(items []string, next string) reply {
	body := `{"value":[` + strings.Join(items, ",") + `]`
	if next != "" {
		body += `,"@odata.nextLink":"` + graphRoot + next + `"`
	}
	return answer(http.StatusOK, body+`}`)
}

func TestCanauxEquipeCursorBackwardsCompatibilityAndBounding(t *testing.T) {
	legacy := []string{
		`{"t1/c1":["2026-12-05T11:00:00Z","r1"]}`,
		`{"t1/c2":["2026-12-07T12:00:00Z",null]}`,
		`{"chats_like":["2026-11-02T10:00:00Z",null,{"depuis":"2026-11-01T10:00:00Z","avant":"2026-11-02T09:00:00Z"}]}`,
	}
	for _, raw := range legacy {
		var decoded orderedMap[chatCursor]
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		encoded, err := json.Marshal(&decoded)
		if err != nil {
			t.Fatalf("marshal %s: %v", raw, err)
		}
		if string(encoded) != raw {
			t.Errorf("round-trip mismatch:\ngot:  %s\nwant: %s", encoded, raw)
		}
	}

	// Null slot 2 collapses cleanly when remainder is cleared, and Reply map stays bounded.
	withRem := `{"t1/c1":["2026-12-07T11:00:00Z","m1",null,{"next":"https://graph.microsoft.com/v1.0/p6","after":"2026-12-07T00:00:00Z","replies":{"r1":{"next":"https://graph.microsoft.com/v1.0/rp6","after":"2026-12-07T00:00:00Z"}}}]}`
	var m orderedMap[chatCursor]
	if err := json.Unmarshal([]byte(withRem), &m); err != nil {
		t.Fatalf("unmarshal remainder cursor: %v", err)
	}
	cur, ok := m.get("t1/c1")
	if !ok || cur.remainder == nil || cur.remainder.Next == "" || len(cur.remainder.Replies) != 1 {
		t.Fatalf("unexpected decoded cursor: %+v", cur)
	}
	cur.remainder.Next = ""
	delete(cur.remainder.Replies, "r1")
	m.set("t1/c1", cur)
	collapsed, err := json.Marshal(&m)
	if err != nil {
		t.Fatal(err)
	}
	if string(collapsed) != `{"t1/c1":["2026-12-07T11:00:00Z","m1"]}` {
		t.Errorf("cleared remainder did not collapse: %s", collapsed)
	}

	rem := &teamRemainder{}
	for i := range maxTeamReplyRemainders + 5 {
		at := instant("2026-12-07T00:00:00Z").Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
		rem.setReply(fmt.Sprintf("msg-%02d", i), replyRemainder{Next: fmt.Sprintf("/n/%d", i), After: at})
	}
	if len(rem.Replies) != maxTeamReplyRemainders {
		t.Fatalf("got %d reply remainders, want %d", len(rem.Replies), maxTeamReplyRemainders)
	}
	for dropped := range 5 {
		id := fmt.Sprintf("msg-%02d", dropped)
		if _, exists := rem.Replies[id]; exists {
			t.Errorf("oldest reply remainder %s was not evicted", id)
		}
	}
}

func TestTeamRootRemainderResumesAcrossPasses(t *testing.T) {
	const baseAt = "2026-12-07T00:00:00Z"
	answers := map[string]reply{
		joinedList:           list(named("t1", "Core")),
		"/teams/t1/channels": list(named("c1", "General")),
	}
	base := channelPosts("t1", "c1")
	// 520 messages: 10 full pages of 50 + 1 page of 20.
	// Pass 1 reads pages 1..5 (250). Pass 2 reads fresh page 1 (0 new) + pages 6..9 (200). Pass 3 reads fresh page 1 + pages 10..11 (70).
	for p := range 11 {
		url := base
		if p > 0 {
			url = fmt.Sprintf("%s&page=%d", base, p+1)
		}
		count := maxChatLimit
		if p == 10 {
			count = 20
		}
		next := ""
		if p < 10 {
			next = fmt.Sprintf("%s&page=%d", base, p+2)
		}
		start := 520 - p*maxChatLimit
		items := pagedPosts("m", baseAt, start, count)
		for offset := range count {
			id := fmt.Sprintf("m-%d", start-offset)
			if id == "m-220" {
				answers[replyPosts("t1", "c1", id)] = list(post("r-220", "2026-12-07T01:04:00Z", `"replyToId":"m-220"`))
			} else {
				answers[replyPosts("t1", "c1", id)] = list()
			}
		}
		answers[url] = replyWithNext(items, next)
	}

	provider := &teams{answers: answers}
	stored := `{"chats":{},"canaux_equipe":{"t1/c1":["` + baseAt + `","m0"]}}` //nolint:misspell // stored name, shared with Python
	pass1 := sweep(t, provider, stored, nil)
	if len(pass1.Messages) != 250 {
		t.Fatalf("pass1 got %d messages, want 250", len(pass1.Messages))
	}
	expectWarnings(t, pass1, 1)

	seen := map[string]bool{}
	for _, msg := range pass1.Messages {
		seen[msg.Ref] = true
	}

	pass2 := sweep(t, provider, string(mustMarshalCursors(t, pass1.Cursors)), nil)
	if len(pass2.Messages) != 201 { // 200 roots (m-270..m-71) + r-220
		t.Fatalf("pass2 got %d messages, want 201", len(pass2.Messages))
	}
	expectWarnings(t, pass2, 0)
	for _, msg := range pass2.Messages {
		seen[msg.Ref] = true
	}

	pass3 := sweep(t, provider, string(mustMarshalCursors(t, pass2.Cursors)), nil)
	if len(pass3.Messages) != 70 {
		t.Fatalf("pass3 got %d messages, want 70", len(pass3.Messages))
	}
	expectWarnings(t, pass3, 0)
	for _, msg := range pass3.Messages {
		seen[msg.Ref] = true
	}
	if len(seen) != 521 {
		t.Fatalf("collected %d unique messages across passes, want 521", len(seen))
	}
	if !seen["r-220"] {
		t.Error("reply on remainder root m-220 was not collected")
	}
	expectCursor(t, pass3.Cursors, cursorTeams, fmt.Sprintf(`{"t1/c1":[%q,"m-520"]}`,
		instant(baseAt).Add(time.Duration(3600+520)*time.Second).Format(time.RFC3339)))
}

func TestTeamReplyRemainderResumesAcrossPasses(t *testing.T) {
	const baseAt = "2026-12-07T00:00:00Z"
	rootAt := "2026-12-07T00:30:00Z"
	answers := map[string]reply{
		joinedList:               list(named("t1", "Core")),
		"/teams/t1/channels":     list(named("c1", "General")),
		channelPosts("t1", "c1"): list(post("root-busy-1", rootAt)),
	}
	rbase := replyPosts("t1", "c1", "root-busy-1")
	for p := range 6 {
		url := rbase
		if p > 0 {
			url = fmt.Sprintf("%s&page=%d", rbase, p+1)
		}
		count := maxChatLimit
		if p == 5 {
			count = 15
		}
		next := ""
		if p < 5 {
			next = fmt.Sprintf("%s&page=%d", rbase, p+2)
		}
		items := pagedPosts("r", baseAt, 265-p*maxChatLimit, count, `"replyToId":"root-busy-1"`)
		answers[url] = replyWithNext(items, next)
	}

	provider := &teams{answers: answers}
	stored := `{"chats":{},"canaux_equipe":{"t1/c1":["` + baseAt + `","m0"]}}` //nolint:misspell // stored name, shared with Python
	pass1 := sweep(t, provider, stored, nil)
	if len(pass1.Messages) != 251 { // 1 root + 250 replies
		t.Fatalf("pass1 got %d messages, want 251", len(pass1.Messages))
	}
	expectWarnings(t, pass1, 1)

	// Pass 2: root-busy-1 did not move, yet its pending reply remainder is resumed and cleared.
	pass2 := sweep(t, provider, string(mustMarshalCursors(t, pass1.Cursors)), nil)
	if len(pass2.Messages) != 15 {
		t.Fatalf("pass2 got %d replies, want 15", len(pass2.Messages))
	}
	for _, msg := range pass2.Messages {
		if msg.ReplyToRef != "root-busy-1" {
			t.Errorf("unexpected replyToRef %q", msg.ReplyToRef)
		}
	}
	expectWarnings(t, pass2, 0)
	expectCursor(t, pass2.Cursors, cursorTeams, fmt.Sprintf(`{"t1/c1":[%q,"r-265"]}`,
		instant(baseAt).Add(time.Duration(3600+265)*time.Second).Format(time.RFC3339)))
}

func TestExpiredTeamRemainderLinksAreDroppedWithWarning(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound, http.StatusGone} {
		// Expired root remainder link.
		rootNext := channelPosts("t1", "c1") + "&skiptoken=expired"
		provider := &teams{answers: map[string]reply{
			joinedList:               list(named("t1", "Core")),
			"/teams/t1/channels":     list(named("c1", "General")),
			channelPosts("t1", "c1"): list(post("m1", "2026-12-07T10:00:00Z")),
			rootNext:                 answer(status, ``),
		}}
		storedRoot := fmt.Sprintf(`{"chats":{},"canaux_equipe":{"t1/c1":["2026-12-07T10:00:00Z","m1",null,{"next":%q,"after":"2026-12-07T00:00:00Z"}]}}`,
			graphRoot+rootNext)
		read := sweep(t, provider, storedRoot, nil)
		expectWarnings(t, read, 1)
		if len(core.UnreadableChatsIn(read.Warnings[0])) != 0 {
			t.Errorf("status %d marked unreadable: %q", status, read.Warnings[0])
		}
		expectCursor(t, read.Cursors, cursorTeams, `{"t1/c1":["2026-12-07T10:00:00Z","m1"]}`)

		// Expired reply remainder link.
		replyNext := replyPosts("t1", "c1", "root-1") + "&skiptoken=expired"
		provider.answers[replyNext] = answer(status, ``)
		storedReply := fmt.Sprintf(`{"chats":{},"canaux_equipe":{"t1/c1":["2026-12-07T10:00:00Z","m1",null,{"replies":{"root-1":{"next":%q,"after":"2026-12-07T00:00:00Z"}}}]}}`,
			graphRoot+replyNext)
		readReply := sweep(t, provider, storedReply, nil)
		expectWarnings(t, readReply, 1)
		if !strings.Contains(readReply.Warnings[0], "root-1") {
			t.Errorf("status %d warning missing message id: %q", status, readReply.Warnings[0])
		}
		expectCursor(t, readReply.Cursors, cursorTeams, `{"t1/c1":["2026-12-07T10:00:00Z","m1"]}`)
	}
}

func TestA429MidRootRemainderSavesProgressAndResumes(t *testing.T) {
	const baseAt = "2026-12-07T00:00:00Z"
	page6 := channelPosts("t1", "c1") + "&page=6"
	page7 := channelPosts("t1", "c1") + "&page=7"
	answers := map[string]reply{
		joinedList:               list(named("t1", "Core")),
		"/teams/t1/channels":     list(named("c1", "General")),
		channelPosts("t1", "c1"): list(post("m-300", "2026-12-07T11:00:00Z")),
		page6:                    replyWithNext(pagedPosts("m", baseAt, 100, maxChatLimit), page7),
		page7:                    answer(http.StatusTooManyRequests, ``, "Retry-After", "30"),
	}
	for offset := range maxChatLimit {
		answers[replyPosts("t1", "c1", fmt.Sprintf("m-%d", 100-offset))] = list()
	}
	answers[replyPosts("t1", "c1", "m-50")] = list()

	provider := &teams{answers: answers}
	stored := fmt.Sprintf(`{"chats":{},"canaux_equipe":{"t1/c1":["2026-12-07T11:00:00Z","m-300",null,{"next":%q,"after":%q}]}}`,
		graphRoot+page6, baseAt)
	paused := sweep(t, provider, stored, nil)
	if len(paused.Messages) != maxChatLimit {
		t.Fatalf("paused pass got %d messages, want %d", len(paused.Messages), maxChatLimit)
	}
	expectCursor(t, paused.Cursors, cursorTeamsPause, `"2026-12-07T12:00:30Z"`)
	expectCursor(t, paused.Cursors, cursorTeamsResume, `"t1"`)
	expectCursor(t, paused.Cursors, cursorTeamsIncomplete, `false`)
	expectWarnings(t, paused, 1)

	var saved map[string]chatCursor
	if err := json.Unmarshal(paused.Cursors[cursorTeams], &saved); err != nil {
		t.Fatal(err)
	}
	if got := saved["t1/c1"].remainder; got == nil || got.Next != graphRoot+page7 {
		t.Fatalf("expected remainder advanced to page7, got %+v", got)
	}

	askedBefore := len(provider.addresses())
	provider.answers[page7] = list(post("m-50", "2026-12-07T01:00:50Z"))
	resumed, err := openTeams(t, provider).Collect(context.Background(), core.CollectRequest{
		Scope: core.CollectTeams, Now: "2026-12-07T12:00:30Z", Cursors: paused.Cursors,
	})
	if err != nil {
		t.Fatal(err)
	}
	expectRefs(t, resumed.Messages, "m-50")
	expectCursor(t, resumed.Cursors, cursorTeams, `{"t1/c1":["2026-12-07T11:00:00Z","m-300"]}`)
	expectCursor(t, resumed.Cursors, cursorTeamsPause, `null`)
	expectCursor(t, resumed.Cursors, cursorTeamsResume, `null`)
	expectCursor(t, resumed.Cursors, cursorTeamsIncomplete, `null`)
	if slices.Contains(provider.addresses()[askedBefore:], page6) {
		t.Errorf("re-fetched already committed page6: %v", provider.addresses()[askedBefore:])
	}
}

func TestA429MidReplyRemainderSavesProgressAndResumes(t *testing.T) {
	const baseAt = "2026-12-07T00:00:00Z"
	rPage6 := replyPosts("t1", "c1", "root-1") + "&page=6"
	rPage7 := replyPosts("t1", "c1", "root-1") + "&page=7"
	answers := map[string]reply{
		joinedList:               list(named("t1", "Core")),
		"/teams/t1/channels":     list(named("c1", "General")),
		channelPosts("t1", "c1"): list(post("m-1", "2026-12-07T11:00:00Z")),
		rPage6:                   replyWithNext(pagedPosts("r", baseAt, 100, maxChatLimit, `"replyToId":"root-1"`), rPage7),
		rPage7:                   answer(http.StatusTooManyRequests, ``, "Retry-After", "30"),
	}

	provider := &teams{answers: answers}
	stored := fmt.Sprintf(`{"chats":{},"canaux_equipe":{"t1/c1":["2026-12-07T11:00:00Z","m-1",null,{"replies":{"root-1":{"next":%q,"after":%q}}}]}}`,
		graphRoot+rPage6, baseAt)
	paused := sweep(t, provider, stored, nil)
	if len(paused.Messages) != maxChatLimit {
		t.Fatalf("paused pass got %d replies, want %d", len(paused.Messages), maxChatLimit)
	}
	expectWarnings(t, paused, 1)

	var saved map[string]chatCursor
	if err := json.Unmarshal(paused.Cursors[cursorTeams], &saved); err != nil {
		t.Fatal(err)
	}
	if rem := saved["t1/c1"].remainder; rem == nil || rem.Replies["root-1"].Next != graphRoot+rPage7 {
		t.Fatalf("expected reply remainder advanced to page7, got %+v", rem)
	}

	askedBefore := len(provider.addresses())
	provider.answers[rPage7] = list(post("r-50", "2026-12-07T01:00:50Z", `"replyToId":"root-1"`))
	resumed, err := openTeams(t, provider).Collect(context.Background(), core.CollectRequest{
		Scope: core.CollectTeams, Now: "2026-12-07T12:00:30Z", Cursors: paused.Cursors,
	})
	if err != nil {
		t.Fatal(err)
	}
	expectRefs(t, resumed.Messages, "r-50")
	expectCursor(t, resumed.Cursors, cursorTeams, `{"t1/c1":["2026-12-07T11:00:00Z","m-1"]}`)
	if slices.Contains(provider.addresses()[askedBefore:], rPage6) {
		t.Errorf("re-fetched already committed rPage6: %v", provider.addresses()[askedBefore:])
	}
}

func mustMarshalCursors(t *testing.T, cursors core.ConnectorCursors) []byte {
	t.Helper()
	raw, err := json.Marshal(cursors)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
