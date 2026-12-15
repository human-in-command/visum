// Pure unit tests of the exchange selection and the brief view helpers: direction by sender, masking
// before the cut, the since bound, the group reply rule, the merge and filters, and the view cuts.
package core

import (
	"strings"
	"testing"
	"time"
)

func exchangeCand(id, channel int64, received, sender string, fromOwner bool) ExchangeCandidate {
	c := ExchangeCandidate{ID: id, ChannelID: channel, ChannelType: "chat_groupe", ReceivedAt: received, FromOwner: fromOwner} //nolint:misspell // stored channel type, shared with Python
	if sender != "" {
		value := sender
		c.Sender = &value
	}
	return c
}

func TestExchangeDirectionNeverCallsTheAgentTheOwner(t *testing.T) {
	agent := exchangeCand(1, 10, "2026-10-20T08:00:00Z", "assistant_presume", true) //nolint:misspell // stored sender value, shared with Python
	if ExchangeDirection(agent) != ExchangeFromAgent || IsOwnerWritten(agent) {
		t.Fatalf("an agent message is never the owner: %q %v", ExchangeDirection(agent), IsOwnerWritten(agent))
	}
	owner := exchangeCand(2, 10, "2026-10-20T08:00:00Z", "titulaire", false) //nolint:misspell // stored sender value, shared with Python
	if ExchangeDirection(owner) != ExchangeFromOwner || !IsOwnerWritten(owner) {
		t.Fatalf("owner message: %q %v", ExchangeDirection(owner), IsOwnerWritten(owner))
	}
	other := exchangeCand(3, 10, "2026-10-20T08:00:00Z", "", false)
	if ExchangeDirection(other) != ExchangeFromPerson {
		t.Fatalf("third person: %q", ExchangeDirection(other))
	}
	legacy := exchangeCand(4, 10, "2026-10-20T08:00:00Z", "", true)
	if ExchangeDirection(legacy) != ExchangeFromOwner {
		t.Fatalf("a senderless owner flag counts: %q", ExchangeDirection(legacy))
	}
}

func TestBoundExchangeTextMasksBeforeCutting(t *testing.T) {
	long := strings.Repeat("word ", 2000)
	text, truncated := BoundExchangeText(long, ExchangeTextBound, "[cut]")
	if !truncated || !strings.HasSuffix(text, "[cut]") {
		t.Fatalf("a long text is cut with its note: truncated=%v tail=%q", truncated, text[len(text)-10:])
	}
	short, truncated := BoundExchangeText("token: fixture-secret-value-never-printed", ExchangeTextBound, "[cut]")
	if truncated || strings.Contains(short, "fixture-secret-value-never-printed") {
		t.Fatalf("a secret is masked whole: %q truncated=%v", short, truncated)
	}
}

func TestExchangeSinceBoundForms(t *testing.T) {
	loc, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	now := "2026-10-20T10:00:00Z"
	bound, err := ExchangeSinceBound("7d", now, loc)
	if err != nil || bound != "2026-10-13T10:00:00Z" {
		t.Fatalf("7d bound: %q %v", bound, err)
	}
	bound, err = ExchangeSinceBound("2026-10-01", now, loc)
	if err != nil || bound != "2026-09-30T22:00:00Z" {
		t.Fatalf("a local date is midnight local: %q %v", bound, err)
	}
	if _, err := ExchangeSinceBound("next week", now, loc); err == nil {
		t.Fatal("an unreadable since is refused")
	}
	if _, err := ExchangeSinceBound("7d", "not a time", loc); err == nil {
		t.Fatal("an unreadable now is refused")
	}
}

func TestGroupReplyKeepWindowAndNextMessage(t *testing.T) {
	person := []ExchangeCandidate{
		exchangeCand(11, 10, "2026-10-20T08:00:00Z", "", false),
		exchangeCand(12, 10, "2026-10-22T08:00:00Z", "", false),
	}
	owner := []ExchangeCandidate{
		exchangeCand(21, 10, "2026-10-19T08:00:00Z", "titulaire", true), //nolint:misspell // stored sender value, shared with Python: before any of hers
		exchangeCand(22, 10, "2026-10-20T20:00:00Z", "titulaire", true), //nolint:misspell // stored sender value, shared with Python: inside the window
		exchangeCand(23, 10, "2026-10-23T09:00:00Z", "titulaire", true), //nolint:misspell // stored sender value, shared with Python: after her last, inside 24 h of it? no: 25 h
		exchangeCand(24, 10, "2026-10-21T20:00:00Z", "titulaire", true), //nolint:misspell // stored sender value, shared with Python: more than 24 h after, but before her next
	}
	kept := GroupReplyKeep(owner, person, 24)
	ids := []int64{}
	for _, m := range kept {
		ids = append(ids, m.ID)
	}
	if len(ids) != 2 || ids[0] != 22 || ids[1] != 24 {
		t.Fatalf("kept replies: %v", ids)
	}
}

func TestCombineFilterAndLastExchanges(t *testing.T) {
	author := []ExchangeCandidate{exchangeCand(1, 10, "2026-10-20T08:00:00Z", "", false)}
	direct := []ExchangeCandidate{exchangeCand(2, 11, "2026-10-20T09:00:00Z", "titulaire", true)} //nolint:misspell // stored sender value, shared with Python
	direct[0].ChannelType = "chat_1a1"                                                            //nolint:misspell // stored channel type, shared with Python
	// Excluding an automated author's own messages drops only hers: the direct owner reply stands.
	combined := CombineExchanges(author, direct, nil, true, 24)
	if len(combined) != 1 || combined[0].ID != 2 {
		t.Fatalf("an automated person's own messages are set aside when asked: %+v", combined)
	}
	withoutAuto := CombineExchanges(author, direct, nil, false, 24)
	if len(withoutAuto) != 2 || withoutAuto[0].ID != 1 || withoutAuto[1].ID != 2 {
		t.Fatalf("kept when not asked, oldest first: %+v", withoutAuto)
	}
	selfAuthor := ExchangeCandidate{ID: 5, ChannelID: 10, ChannelType: "chat_groupe", ReceivedAt: "2026-10-20T07:00:00Z"} //nolint:misspell // stored channel type, shared with Python
	dropped := CombineExchanges([]ExchangeCandidate{selfAuthor}, nil, nil, true, 24)
	if len(dropped) != 0 {
		t.Fatalf("excluded take: %+v", dropped)
	}
	since := "2026-10-20T08:30:00Z"
	filtered := FilterExchanges(combined, &since, nil, nil)
	if len(filtered) != 1 || filtered[0].ID != 2 {
		t.Fatalf("since filter: %+v", filtered)
	}
	byType := FilterExchanges(combined, nil, []string{"chat_1a1"}, nil) //nolint:misspell // stored channel type, shared with Python
	if len(byType) != 1 || byType[0].ID != 2 {
		t.Fatalf("type filter: %+v", byType)
	}
	if got := LastExchanges(combined, 1); len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("last one: %+v", got)
	}
	if got := LastExchanges(combined, 0); len(got) != 0 {
		t.Fatalf("zero asked: %+v", got)
	}
	if ExchangeCount(nil, true) != ExchangeSinceCount || ExchangeCount(nil, false) != ExchangeDefaultCount {
		t.Fatal("the defaults by since presence")
	}
	asked := 3
	if ExchangeCount(&asked, true) != 3 {
		t.Fatal("the asked count wins")
	}
}

func TestExchangeBodyAndEntryKeepFullSourceText(t *testing.T) {
	if got := ExchangeBody("conversation_mail", "Renewal", "line one"); got != "Subject: Renewal\nline one" {
		t.Fatalf("a mail keeps its subject: %q", got)
	}
	if got := ExchangeBody("chat_1a1", "Renewal", ""); got != "Renewal" { //nolint:misspell // stored channel type, shared with Python
		t.Fatalf("an empty body falls back to the subject: %q", got)
	}
	c := exchangeCand(7, 10, "2026-10-20T08:00:00Z", "titulaire", true) //nolint:misspell // stored sender value, shared with Python
	c.ChannelType = "conversation_mail"                                 //nolint:misspell // stored channel type, shared with Python
	entry := PresentExchange(c, "Fixture chat", "2026-10-20T10:00+02:00", "Renewal", "Please renew the contract.", "")
	if entry.Text != "Subject: Renewal\nPlease renew the contract." || entry.Truncated || entry.Direction != ExchangeFromOwner {
		t.Fatalf("full text entry: %+v", entry)
	}
}

func TestExtractLineCutsAtAWordEnd(t *testing.T) {
	line, cut := ExtractLine("one  two\nthree four five", 12)
	if !cut || !strings.HasSuffix(line, "…") || strings.Contains(line, "  ") { //nolint:misspell // the ellipsis mark assertion
		t.Fatalf("excerpt: %q cut=%v", line, cut)
	}
	line, cut = ExtractLine("short text", 60)
	if cut || line != "short text" {
		t.Fatalf("whole line: %q cut=%v", line, cut)
	}
}

func TestViewHelpers(t *testing.T) {
	if got := FirstWords("one two three four", 2); got != "one two …" { //nolint:misspell // the ellipsis mark assertion
		t.Fatalf("first words: %q", got)
	}
	if got := FirstWords("one two", 40); got != "one two" {
		t.Fatalf("whole words: %q", got)
	}
	if !IsSourceFailing([]string{"boom a", "boom b", "boom c"}, "warn") {
		t.Fatal("three error passes fail")
	}
	if IsSourceFailing([]string{"warn x", "boom b", "boom c"}, "warn") {
		t.Fatal("a warning pass is not a failure")
	}
	if IsSourceFailing([]string{"boom"}, "warn") {
		t.Fatal("one pass never fails")
	}
	if CaseReason("attente_titulaire", "2026-10-19T09:00+02:00", "2026-10-20T09:00+02:00") != CaseReasonLate { //nolint:misspell // stored case state, shared with Python
		t.Fatal("a past deadline is late")
	}
	if CaseReason("attente_titulaire", "2026-10-21T09:00+02:00", "2026-10-20T09:00+02:00") != CaseReasonWaiting { //nolint:misspell // stored case state, shared with Python
		t.Fatal("a future deadline still waits")
	}
	if CaseReason("ouvert", "", "2026-10-20T09:00+02:00") != "" {
		t.Fatal("an open case without deadline shows nothing")
	}
}

func TestWordsAroundAndCloseNames(t *testing.T) {
	text := "thanks detailed note signed copy attached renewal contract draft final version ready review"
	around := WordsAround(text, func(window string) bool {
		return strings.Contains(window, "signed")
	}, 4)
	if !strings.Contains(around, "signed") {
		t.Fatalf("around the hit: %q", around)
	}
	if got := WordsAround(text, func(string) bool { return false }, 3); got != "thanks detailed note …" { //nolint:misspell // the ellipsis mark assertion
		t.Fatalf("nowhere holds: %q", got)
	}
	names := CloseNames("Nadia Essa", []string{"Nadia Essai", "Victor Roche", "Nadia Essay"})
	if len(names) == 0 || names[0] != "nadia essai" {
		t.Fatalf("close names: %v", names)
	}
}

func TestChooseAtCoreAndOrderAttendees(t *testing.T) {
	shown, left := ChooseConversations([]int64{9}, []int64{1, 2, 3, 4, 5, 6, 7}, []int64{7, 6})
	if len(shown) != ViewDiscussions || shown[0] != 9 || left != 3 {
		t.Fatalf("chosen: %v left=%d", shown, left)
	}
	core := AtCore([]int64{1, 2, 3}, []int64{1, 1, 2}, []int64{3})
	if len(core) != 2 {
		t.Fatalf("at core keeps the direct and the half: %v", core)
	}
	organizer := int64(5)
	ordered := OrderAttendees([]int64{7, 5, 9, 5, 3}, &organizer, map[int64]bool{9: true})
	if len(ordered) != 4 || ordered[0] != 5 || ordered[1] != 9 {
		t.Fatalf("organizer then open: %v", ordered)
	}
}

func TestLatestMeetingMessagesSidesAndLast(t *testing.T) {
	messages := []MeetingMessage{
		{ID: 1, ReceivedAt: "2026-10-20T08:00:00Z"},
		{ID: 2, ReceivedAt: "2026-10-20T09:00:00Z", FromOwner: true},
		{ID: 3, ReceivedAt: "2026-10-20T10:00:00Z"},
	}
	last := LatestMeetingMessages(messages, false, "2026-10-20T00:00:00Z", nil)
	if len(last) != 1 || last[0].ID != 3 {
		t.Fatalf("not close: the last one: %+v", last)
	}
	closeList := LatestMeetingMessages(messages, true, "2026-10-20T00:00:00Z", map[int64]bool{3: true})
	if len(closeList) != 2 || closeList[0].ID != 1 || closeList[1].ID != 2 {
		t.Fatalf("close: five of each side, oldest first: %+v", closeList)
	}
	_ = time.UTC
}
