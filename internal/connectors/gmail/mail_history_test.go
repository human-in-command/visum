package gmail

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func historyMailJSON(id string) string {
	raw, _ := json.Marshal(gmailMessage{
		ID:           id,
		ThreadID:     "t-" + id,
		LabelIDs:     []string{"INBOX"},
		InternalDate: "1768377720000",
		Payload: &gmailPart{
			PartID:   "0",
			MimeType: "text/plain",
			Headers:  []gmailHeader{{Name: "From", Value: "alex@example.test"}, {Name: "Subject", Value: "S-" + id}},
			Body:     &gmailBody{Size: 5, Data: b64url("hello")},
		},
	})
	return string(raw)
}

func mailOnlyToken() core.ConnectorToken {
	tok := stored(time.Hour)
	tok.Scope = "https://www.googleapis.com/auth/gmail.readonly"
	return tok
}

func TestSendAsAliasesCountAsTheOwner(t *testing.T) {
	tok := mailOnlyToken()
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"emailAddress":"Camille@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[{"sendAsEmail":"camille@example.test"},{"sendAsEmail":" Alias@Example.test "}]}`),
	}}
	owner, err := openAccount(t, google, &tok, application()).Owner(context.Background())
	if err != nil || owner.Mail != "camille@example.test" ||
		!slices.Equal(owner.Addresses, []string{"camille@example.test", "alias@example.test"}) {
		t.Errorf("got %+v, %v", owner, err)
	}
}

func TestAnUnreadableAliasListIsNotCached(t *testing.T) {
	tok := mailOnlyToken()
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"emailAddress":"camille@example.test"}`),
		answer(http.StatusForbidden, `{"error":{"status":"PERMISSION_DENIED"}}`),
		answer(http.StatusOK, `{"emailAddress":"camille@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[{"sendAsEmail":"alias@example.test"}]}`),
	}}
	acc := openAccount(t, google, &tok, application())
	first, err := acc.Owner(context.Background())
	if err != nil || !slices.Equal(first.Addresses, []string{"camille@example.test"}) {
		t.Fatalf("first: %+v, %v", first, err)
	}
	second, err := acc.Owner(context.Background())
	if err != nil || len(second.Addresses) != 2 {
		t.Errorf("second: %+v, %v", second, err)
	}
}

func TestHistoryResumeKeepsWhatOnePassCouldNotFetch(t *testing.T) {
	ctx := context.Background()
	tok := mailOnlyToken()
	history := `{"history":[` +
		`{"id":"11","messagesAdded":[{"message":{"id":"a"}}]},` +
		`{"id":"12","messagesAdded":[{"message":{"id":"b"}},{"message":{"id":"c"}}]},` +
		`{"id":"13","labelsAdded":[{"message":{"id":"z"}}]},` +
		`{"id":"14","messagesAdded":[{"message":{"id":"d"}}],"labelsRemoved":[{"message":{"id":"e"},"labelIds":["SPAM"]},` +
		`{"message":{"id":"y"},"labelIds":["UNREAD"]}]},` +
		`{"id":"15","messagesAdded":[{"message":{"id":"f"}}]}],"historyId":"20"}`
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"emailAddress":"camille@example.test","historyId":"99"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusOK, history),
		answer(http.StatusOK, historyMailJSON("f")),
		answer(http.StatusOK, historyMailJSON("e")),
		answer(http.StatusOK, historyMailJSON("d")),
		answer(http.StatusOK, historyMailJSON("c")),
	}}
	acc := openAccount(t, google, &tok, application())
	first, err := acc.Collect(ctx, core.CollectRequest{
		Cursors:   core.ConnectorCursors{cursorHistory: json.RawMessage(`"10"`), cursorSeen: json.RawMessage(`[]`)},
		MailLimit: 1,
		Scope:     core.CollectWithoutTeams,
	})
	if err != nil || len(first.Messages) != 4 {
		t.Fatalf("first pass: %+v, %v", first, err)
	}
	if !strings.Contains(google.asked[2].query, "startHistoryId=10") {
		t.Errorf("history not asked from the stored position: %q", google.asked[2].query)
	}
	if h, _ := cursor[string](first.Cursors, cursorHistory); h != "20" {
		t.Errorf("history cursor %q, want 20", h)
	}
	if backlog, _ := cursor[[]string](first.Cursors, cursorBacklog); !slices.Equal(backlog, []string{"b", "a"}) {
		t.Errorf("backlog %v, want [b a]", backlog)
	}

	google = &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"emailAddress":"camille@example.test","historyId":"99"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusOK, `{"historyId":"21"}`),
		answer(http.StatusOK, historyMailJSON("b")),
		answer(http.StatusOK, historyMailJSON("a")),
	}}
	acc = openAccount(t, google, &tok, application())
	second, err := acc.Collect(ctx, core.CollectRequest{Cursors: first.Cursors, MailLimit: 1, Scope: core.CollectWithoutTeams})
	if err != nil || len(second.Messages) != 2 {
		t.Fatalf("second pass: %+v, %v", second, err)
	}
	if backlog, _ := cursor[[]string](second.Cursors, cursorBacklog); len(backlog) != 0 {
		t.Errorf("backlog %v, want empty", backlog)
	}
	if h, _ := cursor[string](second.Cursors, cursorHistory); h != "21" {
		t.Errorf("history cursor %q, want 21", h)
	}
}

func TestAHistoryTooOldWarnsNamingTheAccountAndListsInstead(t *testing.T) {
	tok := mailOnlyToken()
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"emailAddress":"camille@example.test","historyId":"99"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusNotFound, `{"error":{"status":"NOT_FOUND"}}`),
		answer(http.StatusOK, `{"messages":[{"id":"m2"},{"id":"m1"}]}`),
		answer(http.StatusOK, historyMailJSON("m2")),
	}}
	acc := openAccount(t, google, &tok, application())
	col, err := acc.Collect(context.Background(), core.CollectRequest{
		Cursors: core.ConnectorCursors{cursorHistory: json.RawMessage(`"5"`), cursorSeen: json.RawMessage(`["m1"]`)},
		Scope:   core.CollectWithoutTeams,
		Now:     passNowISO,
	})
	if err != nil || len(col.Messages) != 1 || col.Messages[0].Ref != "m2" {
		t.Fatalf("got %+v, %v", col, err)
	}
	named := false
	for _, warning := range col.Warnings {
		named = named || strings.Contains(warning, "camille@example.test")
	}
	if !named {
		t.Errorf("no warning names the account: %v", col.Warnings)
	}
	if h, _ := cursor[string](col.Cursors, cursorHistory); h != "99" {
		t.Errorf("history cursor %q, want the fresh position 99", h)
	}
	// no position time was stored: the start is left to the store
	want := core.CollectionGap{Channel: mailGapChannel, To: passNowISO, Reason: core.GapHistoryExpired}
	if !slices.Equal(col.Gaps, []core.CollectionGap{want}) {
		t.Errorf("gaps %+v, want %+v", col.Gaps, want)
	}
}

const passNowISO = "2026-01-15T12:00:00Z"

func TestAListingCutByItsCapRecordsAGapEndingAtTheOldestListed(t *testing.T) {
	const positionAt = "2026-01-10T00:00:00Z"
	tok := mailOnlyToken()
	answers := []reply{
		answer(http.StatusOK, `{"emailAddress":"camille@example.test","historyId":"99"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusNotFound, `{"error":{"status":"NOT_FOUND"}}`),
	}
	for page := range maxListPages {
		answers = append(answers, answer(http.StatusOK,
			fmt.Sprintf(`{"messages":[{"id":"m%d"}],"nextPageToken":"p%d"}`, page, page+1)))
	}
	for read := range maxCollectPages {
		answers = append(answers, answer(http.StatusOK, historyMailJSON(fmt.Sprintf("m%d", read))))
	}
	answers = append(answers, answer(http.StatusOK, `{"id":"m39","internalDate":"1768377720000"}`))
	google := &fakeGoogle{answers: answers}
	col, err := openAccount(t, google, &tok, application()).Collect(context.Background(), core.CollectRequest{
		Cursors: core.ConnectorCursors{
			cursorHistory:    json.RawMessage(`"5"`),
			cursorSeen:       json.RawMessage(`[]`),
			cursorPositionAt: json.RawMessage(`"` + positionAt + `"`),
		},
		MailLimit: 1,
		Scope:     core.CollectWithoutTeams,
		Now:       passNowISO,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []core.CollectionGap{
		{Channel: mailGapChannel, From: positionAt, To: passNowISO, Reason: core.GapHistoryExpired},
		{Channel: mailGapChannel, From: positionAt, To: "2026-01-14T08:02:00Z", Reason: core.GapPageLimit},
	}
	if !slices.Equal(col.Gaps, want) {
		t.Errorf("gaps %+v, want %+v", col.Gaps, want)
	}
	if at, _ := cursor[string](col.Cursors, cursorPositionAt); at != passNowISO {
		t.Errorf("position time %q, want the pass instant", at)
	}
}

func TestTheGapOfACutListingEndsAtTheOldestMailStillHeld(t *testing.T) {
	queue := make([]string, maxBacklog+10)
	for i := range queue {
		queue[i] = strconv.Itoa(i)
	}
	// all listed ones are read or kept
	if got := oldestListedKept(queue, 6, 4); got != "5" {
		t.Errorf("got %q, want the oldest listed", got)
	}
	// the backlog drops the tail: the dropped mails must stay inside the window
	if got := oldestListedKept(queue, len(queue), 4); got != strconv.Itoa(maxBacklog+3) {
		t.Errorf("got %q, want the oldest kept", got)
	}
	if got := oldestListedKept(nil, 0, 0); got != "" {
		t.Errorf("got %q, want none", got)
	}
}

func TestQueueMailsOrdersDedupesAndSkipsKnown(t *testing.T) {
	got := queueMails([]string{"n2", "n1", "", "old"}, []string{"b1", "n1", "b2"}, map[string]bool{"old": true})
	if !slices.Equal(got, []string{"n2", "n1", "b1", "b2"}) {
		t.Errorf("got %v", got)
	}
	kept, dropped := capBacklog(make([]string, maxBacklog+3))
	if len(kept) != maxBacklog || dropped != 3 {
		t.Errorf("got %d kept, %d dropped", len(kept), dropped)
	}
}
