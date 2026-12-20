package m365

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const (
	sweepNow   = "2026-12-07T12:00:00Z"
	joinedList = "/me/joinedTeams"
)

// sweep runs a pass of Teams where the chats are known and still.
func sweep(t *testing.T, provider *teams, cursors string, change func(*core.CollectRequest)) core.Collection {
	t.Helper()
	request := core.CollectRequest{Scope: core.CollectTeams, Now: sweepNow, Cursors: cursorsOf(t, cursors)}
	if change != nil {
		change(&request)
	}
	read, err := openTeams(t, provider).Collect(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range contracttest.NormalizationProblems(read) {
		t.Error(problem)
	}
	if len(read.FailedSections) != 0 {
		t.Errorf("these sections failed: %v, %q", read.FailedSections, read.Warnings)
	}
	return read
}

func named(id, name string) string { return `{"id":"` + id + `","displayName":"` + name + `"}` }

// channelPosts and replyPosts are the addresses of the messages of a channel and of the replies to one.
func channelPosts(team, channel string) string {
	return "/teams/" + team + "/channels/" + channel + "/messages?$top=50"
}

func replyPosts(team, channel, root string) string {
	return "/teams/" + team + "/channels/" + channel + "/messages/" + root + "/replies?$top=50"
}

func TestAFirstSweepReadsTwoWeeksAndTheReplies(t *testing.T) {
	provider := &teams{answers: map[string]reply{
		joinedList:           list(named("t1", "Core")),
		"/teams/t1/channels": list(named("c1", "General"), named("c2", "Empty"), named("c2", "Empty")),
		channelPosts("t1", "c1"): list(post("new", "2026-12-05T10:00:00Z", `"subject":"Release"`),
			post("old", "2026-11-01T10:00:00Z")),
		replyPosts("t1", "c1", "new"): list(post("r1", "2026-12-05T11:00:00Z")),
		channelPosts("t1", "c2"):      list()}}
	read := sweep(t, provider, `{"chats":{}}`, nil)
	if !read.FirstPass || !slices.Equal(read.InitialSections, []string{sectionTeams}) {
		t.Errorf("first=%t, initial %v", read.FirstPass, read.InitialSections)
	}
	expectRefs(t, read.Messages, "new", "r1")
	if read.Messages[0].Subject != "Release" || read.Messages[1].ReplyToRef != "new" {
		t.Errorf("got %+v", read.Messages)
	}
	if len(read.Channels) != 2 || read.Channels[0].Ref != "t1/c1" || read.Channels[0].Type != core.ChannelTypeTeam ||
		read.Channels[0].Title != "Core / General" {
		t.Errorf("got %+v", read.Channels)
	}
	expectCursor(t, read.Cursors, cursorTeams, `{"t1/c1":["2026-12-05T11:00:00Z","r1"],"t1/c2":["`+sweepNow+`",null]}`)
	expectCursor(t, read.Cursors, cursorTeamsSweptAt, `"`+sweepNow+`"`)
	expectCursor(t, read.Cursors, cursorTeamsIncomplete, `null`)
	expectWarnings(t, read, 0)
}

func TestANewReplyToAnOldMessageIsGivenAlone(t *testing.T) {
	const moved = "2026-12-07T11:30:00Z"
	provider := &teams{answers: map[string]reply{
		joinedList:                   list(named("t1", "Core")),
		"/teams/t1/channels":         list(named("c1", "General")),
		channelPosts("t1", "c1"):     list(post("m1", "2026-12-05T10:00:00Z", `"lastModifiedDateTime":"`+moved+`"`)),
		replyPosts("t1", "c1", "m1"): list(post("r2", moved, `"replyToId":"m1"`), post("r1", "2026-12-05T11:00:00Z", `"replyToId":"m1"`))}}
	read := sweep(t, provider, `{"chats":{},"canaux_equipe":{"t1/c1":["2026-12-05T11:00:00Z","r1"]}}`, nil) //nolint:misspell // stored name, shared with Python
	if read.FirstPass {
		t.Error("a known account is told new")
	}
	expectRefs(t, read.Messages, "r2")
	expectCursor(t, read.Cursors, cursorTeams, `{"t1/c1":["`+moved+`","r2"]}`)
}

func TestARefusedChannelIsCountedAndABrokenOneIsTold(t *testing.T) {
	const stored = `{"team12345678/19:room1234567890":["2026-12-01T00:00:00Z","m0"]}`
	provider := &teams{answers: map[string]reply{
		joinedList:                                        list(named("team12345678", "Core"), named("shut", "Shut")),
		"/teams/team12345678/channels":                    list(named("c-403", "Secret"), named("c-404", "Gone"), named("19:room1234567890", "Ops")),
		"/teams/shut/channels":                            answer(http.StatusForbidden, ``),
		channelPosts("team12345678", "c-403"):             answer(http.StatusForbidden, ``),
		channelPosts("team12345678", "19:room1234567890"): answer(http.StatusServiceUnavailable, ``)}}
	read := sweep(t, provider, `{"chats":{},"canaux_equipe":`+stored+`}`, nil) //nolint:misspell // stored name, shared with Python
	expectCursor(t, read.Cursors, cursorTeams, stored)
	expectWarnings(t, read, 2)
	told := strings.Join(read.Warnings, " | ")
	if !slices.Equal(core.UnreadableChatsIn(told), []string{"team1234/19:room1234567"}) || !strings.Contains(told, "3 team channel(s)") {
		t.Errorf("got %q", told)
	}
}

func TestA429PausesTheSweepAndTheNextOneResumes(t *testing.T) {
	first, second := post("m1", "2026-12-06T10:00:00Z"), post("m2", "2026-12-06T11:00:00Z")
	provider := &teams{answers: map[string]reply{
		joinedList:                   list(named("t0", "Zero"), named("t1", "Core"), named("t2", "Two")),
		"/teams/t0/channels":         list(),
		"/teams/t1/channels":         list(named("c1", "One"), named("c2", "Two"), named("c3", "Three")),
		"/teams/t2/channels":         list(),
		channelPosts("t1", "c1"):     list(first),
		replyPosts("t1", "c1", "m1"): list(),
		channelPosts("t1", "c2"):     answer(http.StatusTooManyRequests, ``, "Retry-After", "29.5"),
		channelPosts("t1", "c3"):     list()}}
	read := sweep(t, provider, `{"chats":{}}`, nil)
	expectRefs(t, read.Messages, "m1")
	expectCursor(t, read.Cursors, cursorTeams, `{"t1/c1":["2026-12-06T10:00:00Z","m1"]}`)
	expectCursor(t, read.Cursors, cursorTeamsPause, `"2026-12-07T12:00:30Z"`)
	expectCursor(t, read.Cursors, cursorTeamsResume, `"t1"`)
	expectCursor(t, read.Cursors, cursorTeamsIncomplete, `true`)
	expectWarnings(t, read, 1)
	if !strings.Contains(read.Warnings[0], "(1 channel(s) read, 2 channel(s) deferred for this team, 1 team(s) not reached)") {
		t.Errorf("got %q", read.Warnings[0])
	}

	// The pause holds the next sweep back, and leaves everything where it was.
	opened := openTeams(t, provider)
	asked := len(provider.addresses())
	waiting, err := opened.Collect(context.Background(), core.CollectRequest{Scope: core.CollectTeams, Now: "2026-12-07T12:00:29Z", Cursors: read.Cursors})
	if err != nil || len(provider.addresses()) != asked {
		t.Errorf("a paused sweep asks %v, %v", provider.addresses()[asked:], err)
	}
	expectCursor(t, waiting.Cursors, cursorTeamsResume, `"t1"`)

	provider.answers[channelPosts("t1", "c2")] = list(second)
	provider.answers[replyPosts("t1", "c2", "m2")] = list()
	resumed, err := opened.Collect(context.Background(), core.CollectRequest{Scope: core.CollectTeams, Now: "2026-12-07T12:00:30Z", Cursors: read.Cursors})
	if err != nil {
		t.Fatal(err)
	}
	if again := provider.addresses()[asked+1]; again != "/teams/t1/channels" {
		t.Errorf("the sweep starts again from %s", again)
	}
	expectRefs(t, resumed.Messages, "m2")
	if !slices.Equal(resumed.InitialSections, []string{sectionTeams}) {
		t.Errorf("a sweep that completes the first one wakes the agent: %v", resumed.InitialSections)
	}
	for _, name := range []string{cursorTeamsPause, cursorTeamsResume, cursorTeamsIncomplete} {
		expectCursor(t, resumed.Cursors, name, `null`)
	}
	// The store takes them away too.
	merged := core.MergeCursors(read.Cursors, resumed.Cursors, core.CursorSectionsForPass(core.PassKindTeams))
	if _, kept := merged[cursorTeamsIncomplete]; kept || string(merged[cursorTeamsResume]) != `null` {
		t.Errorf("the store keeps %s and %s", merged[cursorTeamsIncomplete], merged[cursorTeamsResume])
	}
}

func TestA429BeforeTheSweepLeavesItAside(t *testing.T) {
	provider := &teams{answers: map[string]reply{joinedList: answer(http.StatusTooManyRequests, ``, "Retry-After", "60")}}
	const stored = `{"chats":{},"canaux_equipe":{"t1/c1":["2026-12-07T10:00:00Z","m1"]},"canaux_equipe_reprise_depuis":"t2"}` //nolint:misspell // stored name, shared with Python
	read := sweep(t, provider, stored, nil)
	expectCursor(t, read.Cursors, cursorTeamsPause, `"2026-12-07T12:01:00Z"`)
	expectCursor(t, read.Cursors, cursorTeamsResume, `"t2"`)
	expectCursor(t, read.Cursors, cursorTeamsIncomplete, `false`)
	expectWarnings(t, read, 1)

	// The chats were limited: not one read of the channels, and the stored resume team stays. Without a wait of Graph,
	// the pause is the interval.
	provider = &teams{answers: map[string]reply{chatMessages("a", reactionMessages): answer(http.StatusTooManyRequests, ``)}}
	read = sweep(t, provider, stored, func(request *core.CollectRequest) {
		request.ReactionChats, request.TeamChannelIntervalMin = []string{"a"}, 5
	})
	if slices.Contains(provider.addresses(), joinedList) {
		t.Errorf("got %v", provider.addresses())
	}
	expectCursor(t, read.Cursors, cursorTeamsPause, `"2026-12-07T12:05:00Z"`)
	expectCursor(t, read.Cursors, cursorTeamsResume, `"t2"`)
}

func TestACappedChannelAndRepliesWarnExplicitly(t *testing.T) {
	const baseAt = "2026-12-07T00:00:00Z"
	pageOf := func(prefix string, start, count int, extra ...string) []string {
		items := make([]string, 0, count)
		for offset := range count {
			idx := start - offset
			at := instant(baseAt).Add(time.Duration(3600+idx) * time.Second).Format(time.RFC3339)
			items = append(items, post(fmt.Sprintf("%s-%d", prefix, idx), at, extra...))
		}
		return items
	}
	listWithNext := func(items []string, next string) reply {
		body := `{"value":[` + strings.Join(items, ",") + `]`
		if next != "" {
			body += `,"@odata.nextLink":"` + graphRoot + next + `"`
		}
		return answer(http.StatusOK, body+`}`)
	}

	answers := map[string]reply{
		joinedList:           list(named("t1", "Core")),
		"/teams/t1/channels": list(named("c1", "General")),
	}
	base := channelPosts("t1", "c1")
	for p := range maxTeamMessagePages {
		url := base
		if p > 0 {
			url = fmt.Sprintf("%s&page=%d", base, p+1)
		}
		next := fmt.Sprintf("%s&page=%d", base, p+2)
		items := pageOf("m", 300-p*maxChatLimit, maxChatLimit)
		for offset := range maxChatLimit {
			answers[replyPosts("t1", "c1", fmt.Sprintf("m-%d", 300-p*maxChatLimit-offset))] = list()
		}
		answers[url] = listWithNext(items, next)
	}
	page6 := fmt.Sprintf("%s&page=6", base)
	answers[page6] = list(post("m-old", "2026-12-07T00:30:00Z"))

	provider := &teams{answers: answers}
	const stored = `{"chats":{},"canaux_equipe":{"t1/c1":["` + baseAt + `","m0"]}}` //nolint:misspell // stored name, shared with Python
	read := sweep(t, provider, stored, nil)
	if slices.Contains(provider.addresses(), page6) {
		t.Errorf("fetched past cap: %v", provider.addresses())
	}
	if len(read.Messages) != maxTeamMessagePages*maxChatLimit {
		t.Errorf("got %d messages, want %d", len(read.Messages), maxTeamMessagePages*maxChatLimit)
	}
	expectWarnings(t, read, 1)
	if !strings.Contains(read.Warnings[0], "t1/c1") || !strings.Contains(read.Warnings[0], "250") ||
		!strings.Contains(read.Warnings[0], "older ones were not read") {
		t.Errorf("unexpected cap warning: %q", read.Warnings[0])
	}

	// Exactly 250 messages without @odata.nextLink on page 5 emits no warning.
	page5 := fmt.Sprintf("%s&page=5", base)
	answers[page5] = list(pageOf("m", 100, maxChatLimit)...)
	exact := sweep(t, &teams{answers: answers}, stored, nil)
	expectWarnings(t, exact, 0)

	// Replies exceeding 250 warn with both the channel and the root message reference.
	replyAnswers := map[string]reply{
		joinedList:               list(named("t1", "Core")),
		"/teams/t1/channels":     list(named("c1", "General")),
		channelPosts("t1", "c1"): list(post("root-busy-1", "2026-12-07T11:00:00Z")),
	}
	rbase := replyPosts("t1", "c1", "root-busy-1")
	for p := range maxTeamMessagePages {
		url := rbase
		if p > 0 {
			url = fmt.Sprintf("%s&page=%d", rbase, p+1)
		}
		next := fmt.Sprintf("%s&page=%d", rbase, p+2)
		items := pageOf("r", 300-p*maxChatLimit, maxChatLimit, `"replyToId":"root-busy-1"`)
		replyAnswers[url] = listWithNext(items, next)
	}
	replyPage6 := fmt.Sprintf("%s&page=6", rbase)
	replyAnswers[replyPage6] = list(post("r-old", "2026-12-07T00:30:00Z", `"replyToId":"root-busy-1"`))

	replyProvider := &teams{answers: replyAnswers}
	replyRead := sweep(t, replyProvider, stored, nil)
	if slices.Contains(replyProvider.addresses(), replyPage6) {
		t.Errorf("fetched replies past cap: %v", replyProvider.addresses())
	}
	expectWarnings(t, replyRead, 1)
	if !strings.Contains(replyRead.Warnings[0], "t1/c1") || !strings.Contains(replyRead.Warnings[0], "root-busy-1") ||
		!strings.Contains(replyRead.Warnings[0], "250") || !strings.Contains(replyRead.Warnings[0], "older ones were not read") {
		t.Errorf("unexpected reply cap warning: %q", replyRead.Warnings[0])
	}
}

func TestA5xxOnRepliesPage1KeepsCursor(t *testing.T) {
	const stored = `{"team12345678/19:room1234567890":["2026-12-05T11:00:00Z","m0"]}`
	provider := &teams{answers: map[string]reply{
		joinedList:                     list(named("team12345678", "Core")),
		"/teams/team12345678/channels": list(named("19:room1234567890", "Ops")),
		channelPosts("team12345678", "19:room1234567890"):     list(post("m1", "2026-12-07T10:00:00Z")),
		replyPosts("team12345678", "19:room1234567890", "m1"): answer(http.StatusServiceUnavailable, ``),
	}}
	read := sweep(t, provider, `{"chats":{},"canaux_equipe":`+stored+`}`, nil) //nolint:misspell // stored name, shared with Python
	expectRefs(t, read.Messages)
	expectCursor(t, read.Cursors, cursorTeams, stored)
	expectWarnings(t, read, 1)
	if !slices.Equal(core.UnreadableChatsIn(read.Warnings[0]), []string{"team1234/19:room1234567"}) {
		t.Errorf("got %q", read.Warnings[0])
	}
}

func TestASweepWaitsForItsInterval(t *testing.T) {
	provider := &teams{answers: map[string]reply{joinedList: list()}}
	const stored = `{"chats":{},"canaux_equipe":{"t1/c1":["2026-12-07T10:00:00Z","m1"]},"canaux_equipe_le":"2026-12-07T11:58:00Z"}` //nolint:misspell // stored names, shared with Python
	for _, c := range []struct {
		interval int
		force    bool
		sweeps   int
	}{{5, false, 0}, {5, true, 1}, {2, false, 1}, {0, false, 1}} {
		provider.asked = nil
		read := sweep(t, provider, stored, func(request *core.CollectRequest) {
			request.TeamChannelIntervalMin, request.ForceTeamChannels = c.interval, c.force
		})
		if asked := provider.addresses(); len(asked) != c.sweeps {
			t.Errorf("%+v: asked %v", c, asked)
		}
		expectCursor(t, read.Cursors, cursorTeams, `{"t1/c1":["2026-12-07T10:00:00Z","m1"]}`)
	}
}

func TestAWaitOutOfReasonIsCut(t *testing.T) {
	provider := &teams{answers: map[string]reply{joinedList: answer(http.StatusTooManyRequests, ``, "Retry-After", "1e30")}}
	read := sweep(t, provider, `{"chats":{}}`, nil)
	expectCursor(t, read.Cursors, cursorTeamsPause, `"`+core.ToUTCISO(instant(sweepNow).Add(24*time.Hour))+`"`)
}
