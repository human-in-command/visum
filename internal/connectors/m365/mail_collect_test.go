// The cases of the Python tests of a whole collection, about the mails: a pass that is cut loses nothing.

package m365

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestCollectReadsDownToWhatIsKnown(t *testing.T) {
	box := &mailbox{mails: mailNumbers(0, 10)}
	read, numbers := box.collect(t, cursorsOf(t, `{"mails_vus":["m5"],"agenda":{}}`))
	expectNumbers(t, numbers, 4, 6, 7, 8, 9) // the fourth shares the page of the known one
	expectWarnings(t, read, 0)
	expectResume(t, read, minute(9), "")
	if read.FirstPass || len(read.InitialSections) != 0 {
		t.Error("a pass with cursors is told a first one")
	}
	if seen, _ := cursor[[]string](read.Cursors, cursorSeen); !slices.Equal(seen, []string{"m9", "m8", "m7", "m6", "m5", "m4"}) {
		t.Errorf("seen: %v", seen)
	}

	_, numbers = box.collect(t, cursorsOf(t, `{"mails_vus":["moved"],"mails_reprise":{"jusqu_a":"`+minute(6)+`"}}`))
	expectNumbers(t, numbers, 6, 7, 8, 9)
}

func TestAFirstPassReadsOnePage(t *testing.T) {
	read, numbers := (&mailbox{mails: mailNumbers(0, 10)}).collect(t, nil)
	expectNumbers(t, numbers, 8, 9)
	expectResume(t, read, minute(9), "")
	if !read.FirstPass || !slices.Equal(read.InitialSections, []string{sectionMails, sectionCalendar}) {
		t.Errorf("first=%t sections=%v", read.FirstPass, read.InitialSections)
	}
	if len(read.Channels) != 2 || string(read.Cursors["v"]) != "1" {
		t.Errorf("%d channels, version %s", len(read.Channels), read.Cursors["v"])
	}
}

func TestWhatAPassLeavesIsReadByTheNextOnes(t *testing.T) {
	for name, status := range map[string]int{"with the filter": 0, "where Graph refuses the filter": http.StatusBadRequest} {
		box := &mailbox{mails: mailNumbers(0, 45), fails: func(_ string, query url.Values) int {
			if strings.HasPrefix(query.Get("$filter"), "receivedDateTime le") {
				return status
			}
			return 0
		}}
		read, numbers := box.collect(t, cursorsOf(t, `{"mails_vus":["m0"],"mails_reprise":{"jusqu_a":"`+minute(0)+`"}}`))
		expectWarnings(t, read, 1)
		expectResume(t, read, minute(0), minute(25))
		if len(numbers) != 20 || numbers[0] != 25 {
			t.Errorf("%s: the first pass gives %v", name, numbers)
		}
		given := set(nil)
		box.mails = append(box.mails, mailNumber(45)) // one more arrives while the rest is still to read
		for passes := 0; ; passes++ {
			for _, n := range numbers {
				given[fmt.Sprint(n)] = true
			}
			if len(read.Warnings) == 0 || passes == 6 {
				break
			}
			read, numbers = box.collect(t, read.Cursors)
		}
		expectWarnings(t, read, 0)
		expectResume(t, read, minute(45), "")
		if len(given) != 45 { // from the first to the forty-fifth
			t.Errorf("%s: %d mails were given", name, len(given))
		}
	}
}

func TestALaterPageThatFailsKeepsTheRest(t *testing.T) {
	box := &mailbox{mails: mailNumbers(0, 10), fails: func(_ string, query url.Values) int {
		if query.Get("$skip") == "2" {
			return http.StatusServiceUnavailable
		}
		return 0
	}}
	read, numbers := box.collect(t, cursorsOf(t, `{"mails_vus":["m0"],"mails_reprise":{"jusqu_a":"`+minute(0)+`"}}`))
	expectNumbers(t, numbers, 8, 9)
	expectResume(t, read, minute(0), minute(8))
	expectWarnings(t, read, 2)
}

func TestAFirstPageThatFailsIsAFailure(t *testing.T) {
	box := &mailbox{fails: func(path string, _ url.Values) int {
		if path != "/me" {
			return http.StatusServiceUnavailable
		}
		return 0
	}}
	_, err := box.open(t).Collect(context.Background(), core.CollectRequest{Scope: core.CollectWithoutTeams})
	if failure := failureOf(t, err); failure.Code != core.CodeExternal || failure.Status != http.StatusServiceUnavailable {
		t.Errorf("%s %d", failure.Code, failure.Status)
	}
}

func TestAScopeWithoutMailsReadsNone(t *testing.T) {
	stored := cursorsOf(t, `{"mails_vus":["m1"],"agenda":null}`) //nolint:misspell // stored name, shared with Python
	for _, scope := range []core.CollectScope{core.CollectNotes, core.CollectTeams} {
		read, err := (&mailbox{mails: mailNumbers(0, 3)}).open(t).Collect(context.Background(),
			core.CollectRequest{Cursors: stored, Scope: scope})
		if err != nil || len(read.Messages) != 0 || string(read.Cursors[cursorSeen]) != `["m1"]` {
			t.Errorf("%s: %d messages, %v", scope, len(read.Messages), err)
		}
		if _, kept := read.Cursors["agenda"]; kept {
			t.Errorf("%s: an empty cursor is kept: its section would not start again", scope)
		}
	}
}

func TestOnlyTheSentItemsMakeAMailOfTheOwner(t *testing.T) {
	sent, forged, copied := mailIn(1, "SENT"), mailNumber(2), mailNumber(3)
	sent.from, forged.from, copied.from = ownAddress, ownAddress, ownAddress
	copied.internetID = sent.internetID
	draft := mailIn(4, "SENT")
	draft.draft = true
	box := &mailbox{mails: []testMail{sent, forged, copied, draft, mailIn(5, "SENT"), mailIn(6, "JUNK"), mailIn(7, "TRASH"),
		mailIn(8, "deep"), mailNumber(9)}, children: map[string][]string{"TRASH": {"under"}, "under": {"deep"}}}
	opened := box.open(t)
	read, err := opened.Collect(context.Background(), core.CollectRequest{Cursors: cursorsOf(t, `{"mails_vus":[]}`),
		Scope: core.CollectWithoutTeams})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, message := range read.Messages {
		got[message.Ref] = message.FromOwner
	}
	if fmt.Sprint(got) != fmt.Sprint(map[string]bool{"m1": true, "m2": false, "m3": true, "m5": false, "m9": false}) {
		t.Errorf("got %v", got)
	}
	if seen, _ := cursor[[]string](read.Cursors, cursorSeen); len(seen) != len(got) {
		t.Errorf("a mail left out is told seen, and could not come back: %v", seen)
	}
}

func TestEveryJunkFolderIsLeftOut(t *testing.T) {
	box := &mailbox{children: map[string][]string{"JUNK": {"J1"}, "J1": {"J2"}, "TRASH": {"T1"}}}
	folders, err := box.open(t).mailFolders(context.Background())
	if err != nil || folders.sent != "SENT" || !slices.Equal(folders.junk, []string{"JUNK", "J1", "J2"}) ||
		!slices.Equal(folders.trash, []string{"TRASH", "T1"}) {
		t.Errorf("got %+v, %v", folders, err)
	}
	status := http.StatusNotFound // a folder deleted meanwhile
	box.fails = func(path string, _ url.Values) int {
		if strings.HasSuffix(path, "/childFolders") {
			return status
		}
		return 0
	}
	if folders, err = box.open(t).mailFolders(context.Background()); err != nil || !slices.Equal(folders.junk, []string{"JUNK"}) {
		t.Errorf("got %+v, %v", folders, err)
	}
	status = http.StatusServiceUnavailable
	if _, err = box.open(t).mailFolders(context.Background()); err == nil {
		t.Error("the folders could not be read, and nothing tells it")
	}
}

// afterJunk is the cursors of a pass that saw the first mail in junk.
func afterJunk(t *testing.T) core.ConnectorCursors {
	t.Helper()
	box := &mailbox{mails: append(mailNumbers(10, 20), mailIn(1, "JUNK"))}
	read, _ := box.collect(t, cursorsOf(t, `{"mails_vus":["m19"],"mails_reprise":{"jusqu_a":"`+minute(19)+`"}}`))
	expectJunk(t, read, "m1")
	return read.Cursors
}

func expectJunk(t *testing.T, read core.Collection, refs ...string) {
	t.Helper()
	if memory, _ := cursor[junkMemory](read.Cursors, cursorJunk); !slices.Equal(memory.refs, refs) {
		t.Errorf("the junk that is followed: %v, want %v", memory.refs, refs)
	}
}

// takenOut is the first mail once it left junk: another id, the same old instant.
func takenOut(folder string) testMail {
	mail := mailIn(1, folder)
	mail.id = "m99"
	return mail
}

func TestAMailThatLeavesJunkIsGivenOnce(t *testing.T) {
	box := &mailbox{mails: append(mailNumbers(10, 20), takenOut(inbox))}
	first, numbers := box.collect(t, afterJunk(t))
	if !slices.Contains(numbers, 99) {
		t.Errorf("the mail is lost: %v", numbers)
	}
	second, numbers := box.collect(t, first.Cursors)
	if slices.Contains(numbers, 99) {
		t.Error("the mail is given twice")
	}
	expectJunk(t, second)
	box.collect(t, second.Cursors)
	if box.searches != 2 {
		t.Errorf("%d searches", box.searches)
	}
	// The write of this mail failed: it is not a seen one, and comes again.
	lost := first.Cursors
	if err := setCursor(lost, cursorSeen, []string{"m19"}); err != nil {
		t.Fatal(err)
	}
	if _, numbers = box.collect(t, lost); !slices.Contains(numbers, 99) {
		t.Error("a mail whose write failed is not tried again")
	}
}

func TestJunkThatStaysOrIsDeletedGivesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		mails    []testMail
		searches int
		followed []string
	}{
		"still in junk": {[]testMail{mailIn(1, "JUNK")}, 0, []string{"m1"}},
		"deleted":       {nil, 1, nil},
		"in the trash":  {[]testMail{takenOut("TRASH")}, 1, nil},
	} {
		box := &mailbox{mails: append(mailNumbers(10, 20), c.mails...)}
		read, numbers := box.collect(t, afterJunk(t))
		if slices.Contains(numbers, 1) || slices.Contains(numbers, 99) || box.searches != c.searches {
			t.Errorf("%s: %v, %d searches", name, numbers, box.searches)
		}
		expectJunk(t, read, c.followed...)
	}
}

func TestASearchInJunkThatFailsIsTriedAgain(t *testing.T) {
	failing := true
	box := &mailbox{mails: append(mailNumbers(10, 20), takenOut(inbox)), fails: func(_ string, query url.Values) int {
		if failing && strings.HasPrefix(query.Get("$filter"), "internetMessageId") {
			return http.StatusServiceUnavailable
		}
		return 0
	}}
	read, numbers := box.collect(t, afterJunk(t))
	expectWarnings(t, read, 1)
	if slices.Contains(numbers, 99) {
		t.Error("a search that fails gives a mail")
	}
	failing = false
	if _, numbers = box.collect(t, read.Cursors); !slices.Contains(numbers, 99) {
		t.Error("the mail is lost")
	}
}

func TestTheSearchesInJunkAreBounded(t *testing.T) {
	known := &junkMemory{}
	for n := range maxJunkSearches + 5 {
		known.set(fmt.Sprintf("j%d", n), junkMail{internetID: fmt.Sprintf("<j%d@example.com>", n), receivedAt: minute(1)})
	}
	cursors := cursorsOf(t, `{"mails_vus":["m19"]}`)
	if err := setCursor(cursors, cursorJunk, known); err != nil {
		t.Fatal(err)
	}
	box := &mailbox{mails: mailNumbers(10, 20)}
	read, _ := box.collect(t, cursors)
	expectJunk(t, read, known.refs[maxJunkSearches:]...)
	if box.searches != maxJunkSearches {
		t.Errorf("%d searches", box.searches)
	}

	// Once Graph throttled the pass, what can wait waits, until the next pass of the same connector.
	throttling := true
	box = &mailbox{mails: mailNumbers(10, 20), fails: func(string, url.Values) int {
		if throttling {
			throttling = false
			return http.StatusTooManyRequests
		}
		return 0
	}}
	opened := box.open(t)
	for _, searches := range []int{0, maxJunkSearches} {
		read, err := opened.Collect(context.Background(), core.CollectRequest{Cursors: cursors, MailLimit: 2,
			Scope: core.CollectWithoutTeams})
		if err != nil || box.searches != searches {
			t.Errorf("%d searches, want %d: %v", box.searches, searches, err)
		}
		expectJunk(t, read, known.refs[searches:]...)
	}
}

func TestTheJunkMemoryIsTheOneOfPython(t *testing.T) {
	const row = `{"z":["\u003cz@example.com\u003e","2026-11-02T00:03:00Z"],"a":["\u003ca@example.com\u003e",null],` +
		`"m":["\u003cm@example.com\u003e","2026-11-02T00:04:00Z"]}`
	cursors := core.ConnectorCursors{cursorJunk: []byte(row)}
	memory, stored := cursor[junkMemory](cursors, cursorJunk)
	if !stored || !slices.Equal(memory.refs, []string{"z", "a", "m"}) || memory.values["z"].internetID != "<z@example.com>" {
		t.Fatalf("got %+v", memory)
	}
	if err := setCursor(cursors, cursorJunk, &memory); err != nil || string(cursors[cursorJunk]) != row {
		t.Errorf("the row comes back as %s, %v", cursors[cursorJunk], err)
	}
	if got := memory.bounded(2).refs; !slices.Equal(got, []string{"z", "m"}) {
		t.Errorf("the most recent are %v", got)
	}
}

func TestACollectedInvitationNamesItsEvent(t *testing.T) {
	token := stored(time.Hour)
	const invitation = `{"value":[{"@odata.type":"#microsoft.graph.eventMessageRequest","id":"m1","receivedDateTime":"2026-01-14T08:00:00Z",` +
		`"parentFolderId":"INBOX","hasAttachments":true}]}`
	folder, none := answer(http.StatusOK, `{"id":"F"}`), answer(http.StatusOK, `{"value":[]}`)
	provider := &microsoft{answers: []reply{answer(http.StatusOK, `{"id":"owner-1"}`), folder, answer(http.StatusNotFound, ``),
		answer(http.StatusNotFound, ``), answer(http.StatusOK, invitation), answer(http.StatusOK, `{"id":"event-1","iCalUId":"uid-1"}`),
		answer(http.StatusForbidden, ``), none}}
	read, err := openAccount(t, provider, &token, nil).Collect(context.Background(), core.CollectRequest{Scope: core.CollectWithoutTeams})
	if err != nil || len(read.Messages) != 1 {
		t.Fatalf("%d messages, %v", len(read.Messages), err)
	}
	got := read.Messages[0]
	if got.MeetingType != "request" || got.EventRef != "event-1" || got.ICalUID != "uid-1" || !got.HasAttachments {
		t.Errorf("got %+v", got)
	}
	expectWarnings(t, read, 1) // its attachments could not be listed: the mail is given all the same

	// An owner who has to sign in again ends the pass: it is not a detail of one mail.
	provider = &microsoft{answers: []reply{answer(http.StatusOK, `{"id":"owner-1"}`), folder, none, answer(http.StatusUnauthorized, ``)}}
	_, err = openAccount(t, provider, &token, nil).Collect(context.Background(), core.CollectRequest{Scope: core.CollectWithoutTeams})
	if failure := failureOf(t, err); failure.Code != core.CodeAuthRequired {
		t.Errorf("code %s", failure.Code)
	}
}

func TestAShort429IsNoted(t *testing.T) {
	token := stored(time.Hour)
	provider := &microsoft{answers: []reply{answer(http.StatusTooManyRequests, ``, "Retry-After", "1"), answer(http.StatusOK, `{"id":"owner-1"}`)}}
	opened := openAccount(t, provider, &token, nil)
	if opened.graph.throttle.limited() {
		t.Error("nothing was asked yet")
	}
	if _, err := opened.Owner(context.Background()); err != nil || !opened.graph.throttle.limited() {
		t.Errorf("throttled=%t %v", opened.graph.throttle.limited(), err)
	}
	worn := stored(-time.Hour)
	provider = &microsoft{answers: []reply{answer(http.StatusTooManyRequests, ``, "Retry-After", "3600")}}
	opened = openAccount(t, provider, &worn, application())
	if _, err := opened.Owner(context.Background()); err == nil || opened.graph.throttle.limited() {
		t.Error("a 429 of the sign-in is told one of Graph")
	}
}

func TestAChannelNamesEachPersonOnce(t *testing.T) {
	person := func(name, address string) graphRecipient {
		var out graphRecipient
		out.Address.Name, out.Address.Address = name, address
		return out
	}
	author := person("Alex", "Alex@Example.com")
	channel := graphMail{ID: "m", Subject: "Quote", From: &author, To: []graphRecipient{person("Camille", "camille@example.com")},
		Cc: []graphRecipient{person("Alex", "alex@example.com"), person("", ""), person("Robin", "robin@example.com")}}.channel()
	if channel.Ref != "m" || channel.Type != core.ChannelMail || channel.Title != "Quote" || !slices.Equal(channel.Members,
		[]core.SourcePerson{{Name: "Alex", Mail: "Alex@Example.com"}, {Name: "Camille", Mail: "camille@example.com"}, {Name: "Robin", Mail: "robin@example.com"}}) {
		t.Errorf("got %+v", channel)
	}
}
