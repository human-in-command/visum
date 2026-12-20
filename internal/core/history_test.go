// Pure unit tests of the historical backfill decisions (ported from the pure cases of the Python suite of
// `assistant/historique.py`): the window, the partition of a page, the resume decision of a source, the chat
// filters, the budget, the conduct on a connector error and the order of the sources.
//
//nolint:misspell // the JSON keys and the stored values are shared with Python, byte for byte
package core

import (
	"reflect"
	"testing"
)

func historyMsg(ref, at string) SourceMessage {
	return SourceMessage{ChannelRef: "chat:1", Ref: ref, ReceivedAt: at}
}

func historyCursorPtr(state, oldest, start string) *HistoryCursor {
	c := HistoryCursor{State: state, Start: start}
	if oldest != "" {
		c.Oldest = &oldest
	}
	return &c
}

func TestHistoryWindowStart(t *testing.T) {
	if got := HistoryWindowStart("2026-11-01T10:00:00Z", 120); got != "2026-07-04T10:00:00Z" {
		t.Errorf("window start: got %q", got)
	}
	if got := HistoryWindowStart("not a date", 120); got != "" {
		t.Errorf("an unreadable now answers empty, got %q", got)
	}
}

func TestHistoryInWindowAndBefore(t *testing.T) {
	start := "2026-07-03T10:00:00Z"
	cases := []struct {
		name, at, want string
	}{
		{"in the window", "2026-08-01T00:00:00Z", "in"},
		{"at the start, kept", "2026-07-03T10:00:00Z", "in"},
		{"before the start", "2026-07-01T00:00:00Z", "out"},
		{"unreadable date", "soon", "out"},
	}
	for _, c := range cases {
		if got := HistoryInWindow(c.at, start); got != (c.want == "in") {
			t.Errorf("%s: in window = %v", c.name, got)
		}
	}
	bound := "2026-10-01T12:00:00.500Z"
	if !HistoryBefore("2026-10-01T11:59:59Z", bound) {
		t.Error("a message under the bound is before it")
	}
	if HistoryBefore("2026-10-01T12:00:00Z", bound) {
		t.Error("a message at the truncated second is not strictly before the bound")
	}
	if HistoryBefore("2026-10-01T12:00:01Z", bound) {
		t.Error("a message past the bound is not before it")
	}
	if !HistoryBefore("2026-10-01T12:00:00Z", "") {
		t.Error("no bound keeps everything")
	}
	if HistoryBefore("unreadable", bound) {
		t.Error("an unreadable date is never before a bound")
	}
}

func TestHistoryPartition(t *testing.T) {
	start, until, collection := "2026-07-01T00:00:00Z", "2026-10-01T00:00:00Z", "2026-09-20T00:00:00Z"
	messages := []SourceMessage{
		historyMsg("a", "2026-09-25T00:00:00Z"), // arrived since the collection bound: left to it
		historyMsg("b", "2026-08-01T00:00:00Z"), // kept
		historyMsg("c", "2026-10-05T00:00:00Z"), // past --until: outside
		historyMsg("d", "2026-06-01T00:00:00Z"), // before the window: outside
		historyMsg("e", "2026-09-20T00:00:00Z"), // at the bound: left to the collection
	}
	kept, outside, left := HistoryPartition(messages, start, until, collection)
	if len(kept) != 1 || kept[0].Ref != "b" {
		t.Errorf("kept: %v", kept)
	}
	if len(outside) != 2 || outside[0].Ref != "c" || outside[1].Ref != "d" {
		t.Errorf("outside: %v", outside)
	}
	if len(left) != 2 || left[0].Ref != "a" || left[1].Ref != "e" {
		t.Errorf("left to the collection: %v", left)
	}
	// no collection bound: only the window cuts
	_, _, left = HistoryPartition(messages, start, until, "")
	if len(left) != 0 {
		t.Errorf("without a bound nothing is left to the collection: %v", left)
	}
}

func TestHistoryKeysAndSuite(t *testing.T) {
	if got := HistoryChatKey("fx-chat-001"); got != "chat:fx-chat-001" {
		t.Errorf("chat key: %q", got)
	}
	if got := HistoryBoundedKey("chat:1", ""); got != "chat:1" {
		t.Errorf("a key without a bound is itself: %q", got)
	}
	if got := HistoryBoundedKey("chat:1", "2026-10-01T00:00:00Z"); got != "chat:1@2026-10-01T00:00:00Z" {
		t.Errorf("bounded key: %q", got)
	}
	for _, suite := range []string{"", "  ", "https://graph.microsoft.com/v1.0/next", "http://x/y"} {
		if got := HistoryReusableSuite(suite); got != "" {
			t.Errorf("suite %q is not reusable, got %q", suite, got)
		}
	}
	if got := HistoryReusableSuite(" opaque-cursor-1 "); got != "opaque-cursor-1" {
		t.Errorf("an opaque suite is reusable: %q", got)
	}
}

func TestHistoryOlderBound(t *testing.T) {
	a, b := "2026-09-01T00:00:00Z", "2026-08-01T00:00:00Z"
	if got := HistoryOlderBound(a, b); got != b {
		t.Errorf("the older bound: %q", got)
	}
	if got := HistoryOlderBound("", b); got != b {
		t.Errorf("an empty bound keeps the other: %q", got)
	}
	if got := HistoryOlderBound(a, ""); got != a {
		t.Errorf("an empty bound keeps the other: %q", got)
	}
	if got := HistoryOlderBound(a, "unreadable"); got != a {
		t.Errorf("an unreadable bound keeps the other: %q", got)
	}
}

func TestHistoryResumeDecision(t *testing.T) {
	start := "2026-07-01T00:00:00Z"
	cases := []struct {
		name   string
		cursor *HistoryCursor
		resume bool
		want   HistoryResume
	}{
		{"no cursor", nil, true, HistoryResume{Action: HistoryResumeFresh}},
		{"no resume", historyCursorPtr("fait", "2026-08-01T00:00:00Z", start), false,
			HistoryResume{Action: HistoryResumeFresh}},
		{"unreadable 403", historyCursorPtr("illisible", "", start), true,
			HistoryResume{Action: HistoryResumeSkip, Unreadable: true}},
		{"already done, wider window", historyCursorPtr("fait", "2026-08-01T00:00:00Z", "2026-08-01T00:00:00Z"), true,
			HistoryResume{Action: HistoryResumeBelow, Before: "2026-08-01T00:00:00Z"}},
		{"already done", historyCursorPtr("fait", "2026-08-01T00:00:00Z", start), true,
			HistoryResume{Action: HistoryResumeSkip}},
		{"in progress", historyCursorPtr("en_cours", "2026-08-01T00:00:00Z", start), true,
			HistoryResume{Action: HistoryResumeBelow, Before: "2026-08-01T00:00:00Z"}},
		{"cursor without position", historyCursorPtr("en_cours", "", start), true,
			HistoryResume{Action: HistoryResumeFresh}},
	}
	for _, c := range cases {
		got := HistoryResumeDecision(c.cursor, c.resume, start)
		if got.Action != c.want.Action || got.Before != c.want.Before || got.Unreadable != c.want.Unreadable {
			t.Errorf("%s: got %+v want %+v", c.name, got, c.want)
		}
		if got.Reason == "" {
			t.Errorf("%s: the decision carries its reason key", c.name)
		}
	}
	// an opaque saved suite is followed on a resume
	cursor := historyCursorPtr("en_cours", "2026-08-01T00:00:00Z", start)
	cursor.Suite = "opaque-2"
	if got := HistoryResumeDecision(cursor, true, start); got.Suite != "opaque-2" {
		t.Errorf("the saved suite is followed: %q", got.Suite)
	}
	cursor.Suite = "https://graph.microsoft.com/next"
	if got := HistoryResumeDecision(cursor, true, start); got.Suite != "" {
		t.Errorf("an expiring nextLink is not followed: %q", got.Suite)
	}
}

func TestHistoryChatFilters(t *testing.T) {
	start := "2026-07-01T00:00:00Z"
	if !HistoryChatInWindow("", start) {
		t.Error("an unknown preview is read")
	}
	if HistoryChatInWindow("2026-06-01T00:00:00Z", start) {
		t.Error("a chat older than the window has nothing to store")
	}
	if !HistoryChatInWindow("2026-08-01T00:00:00Z", start) {
		t.Error("a chat of the window is kept")
	}
	channel := SourceChannel{Ref: "fx-chat-001", Title: "Fixture delivery team"}
	if HistoryChatMatches(channel, " fx-chat-001 ") == "" {
		t.Error("the exact Graph id matches")
	}
	if HistoryChatMatches(channel, "fixture delivery TEAM") == "" {
		t.Error("the exact title matches, case aside")
	}
	if HistoryChatMatches(channel, "delivery") != "" {
		t.Error("a fragment of the title does not match")
	}
	if HistoryChatMatches(channel, "") != "" {
		t.Error("a blank reference matches nothing")
	}
}

func TestHistoryChatConcerned(t *testing.T) {
	idents := HistoryIdentitiesOf([]StoredIdentity{
		{Kind: "compte_id", Value: "aad-7"},
		{Kind: "mail", Value: " Fixture@Example.COM "},
		{Kind: "telephone", Value: "+33 6 12 34 56 78"},
		{Kind: "messagerie_id", Value: " WA-99 "},
	}, "33")
	member := SourceChannel{Members: []SourcePerson{
		{Name: "A", AccountID: "aad-7"},
		{Name: "B", Mail: "fixture@example.com"},
		{Name: "C", Phone: "+33612345678"},
		{Name: "D", MessagingID: "wa-99"},
		{Name: "E", AccountID: "aad-8"},
	}}
	if !HistoryChatConcerned(member, idents) {
		t.Error("the account id, the mail, the phone and the messaging id all concern the person")
	}
	strangers := SourceChannel{Members: []SourcePerson{{Name: "E", AccountID: "aad-8"}}}
	if HistoryChatConcerned(strangers, idents) {
		t.Error("a stranger does not concern the person")
	}
	if HistoryChatConcerned(strangers, HistoryIdentitiesOf(nil, "33")) {
		t.Error("no identity concerns nobody")
	}
}

func TestHistoryBudgetAndPageDone(t *testing.T) {
	if HistoryBudgetSpent(10, 0) {
		t.Error("no budget is never spent")
	}
	if !HistoryBudgetSpent(10, 10) {
		t.Error("the budget is spent at its bound")
	}
	if HistoryBudgetSpent(9.5, 10) {
		t.Error("the budget is not spent under its bound")
	}
	start := "2026-07-01T00:00:00Z"
	if !HistoryPageDone("", start, "") {
		t.Error("no next page: done")
	}
	if !HistoryPageDone("2026-06-01T00:00:00Z", start, "next") {
		t.Error("the oldest item under the window: done")
	}
	if HistoryPageDone("2026-08-01T00:00:00Z", start, "next") {
		t.Error("a next page inside the window: not done")
	}
}

func TestHistoryErrorConduct(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		retried  bool
		failures int
		want     HistoryConduct
	}{
		{"a 403 is unreadable", 403, false, 0, HistoryConductUnreadable},
		{"a first 429 is retried", 429, false, 0, HistoryConductRetry429},
		{"a second 429 stops the run", 429, true, 0, HistoryConductRateLimited},
		{"four failures fail the source", 500, false, 3, HistoryConductSourceFailed},
		{"five failures stop the run", 500, false, 4, HistoryConductStop},
	}
	for _, c := range cases {
		if got := HistoryErrorConduct(c.status, c.retried, c.failures); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}

func TestOrderHistorySources(t *testing.T) {
	chats := []HistorySourceChat{
		{Channel: SourceChannel{Ref: "old"}, Preview: "2026-07-02T00:00:00Z"},
		{Channel: SourceChannel{Ref: "new"}, Preview: "2026-09-01T00:00:00Z"},
		{Channel: SourceChannel{Ref: "unknown"}},
	}
	ordered := OrderHistorySources(chats)
	got := []string{}
	for _, c := range ordered {
		got = append(got, c.Channel.Ref)
	}
	if want := []string{"new", "old", "unknown"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sources order: got %v want %v", got, want)
	}
}

func TestHistoryProgressDue(t *testing.T) {
	if !HistoryProgressDue(0, 0, 30, true) {
		t.Error("a forced emission is due")
	}
	if HistoryProgressDue(40, 20, 30, false) {
		t.Error("not yet thirty seconds: not due")
	}
	if !HistoryProgressDue(50, 20, 30, false) {
		t.Error("thirty seconds passed: due")
	}
}
