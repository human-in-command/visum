package gmail

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const backlogSince = "2026-01-02T00:00:00Z"

func waiting(count int) json.RawMessage {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = fmt.Sprintf("b%d", i)
	}
	raw, _ := json.Marshal(ids)
	return raw
}

// collectBacklog runs one pass over a stored backlog: the discovery answers, then the mails read, then extra.
func collectBacklog(
	t *testing.T,
	cursors core.ConnectorCursors,
	discovery []reply,
	read []string,
	extra ...reply,
) core.Collection {
	t.Helper()
	answers := []reply{
		answer(http.StatusOK, `{"emailAddress":"camille@example.test","historyId":"99"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
	}
	answers = append(answers, discovery...)
	for _, id := range read {
		answers = append(answers, answer(http.StatusOK, historyMailJSON(id)))
	}
	tok := mailOnlyToken()
	google := &fakeGoogle{answers: append(answers, extra...)}
	col, err := openAccount(t, google, &tok, application()).Collect(context.Background(), core.CollectRequest{
		Cursors: cursors, MailLimit: 1, Scope: core.CollectWithoutTeams, Now: passNowISO,
	})
	if err != nil || len(google.asked) != len(google.answers) {
		t.Fatalf("%d requests of %d, %v", len(google.asked), len(google.answers), err)
	}
	return col
}

func historyCursors(backlog int) core.ConnectorCursors {
	return core.ConnectorCursors{
		cursorHistory:      json.RawMessage(`"10"`),
		cursorSeen:         json.RawMessage(`[]`),
		cursorPositionAt:   json.RawMessage(`"2026-01-10T00:00:00Z"`),
		cursorBacklog:      waiting(backlog),
		cursorBacklogSince: json.RawMessage(`"` + backlogSince + `"`),
	}
}

func TestABacklogOverItsCapRecordsOneGapHoldingTheDroppedMails(t *testing.T) {
	col := collectBacklog(t, historyCursors(maxBacklog+maxCollectPages+3),
		[]reply{answer(http.StatusOK, `{"historyId":"21"}`)}, []string{"b0", "b1", "b2", "b3"})
	// the dropped mails arrived between the start of the backlog and now
	want := []core.CollectionGap{{Channel: mailGapChannel, From: backlogSince, To: passNowISO, Reason: core.GapPageLimit}}
	if !slices.Equal(col.Gaps, want) {
		t.Errorf("gaps %+v, want %+v", col.Gaps, want)
	}
	if since, _ := cursor[string](col.Cursors, cursorBacklogSince); since != backlogSince {
		t.Errorf("backlog start %q, want it kept", since)
	}
}

func TestABacklogWithNoRecordedStartIsDatedByItsLastDroppedMail(t *testing.T) {
	cursors := historyCursors(maxBacklog + maxCollectPages + 1)
	delete(cursors, cursorBacklogSince)
	col := collectBacklog(t, cursors, []reply{answer(http.StatusOK, `{"historyId":"21"}`)},
		[]string{"b0", "b1", "b2", "b3"}, answer(http.StatusOK, `{"id":"old","internalDate":"1768377720000"}`))
	want := []core.CollectionGap{
		{Channel: mailGapChannel, From: "2026-01-14T08:02:00Z", To: passNowISO, Reason: core.GapPageLimit},
	}
	if !slices.Equal(col.Gaps, want) {
		t.Errorf("gaps %+v, want %+v", col.Gaps, want)
	}
}

func TestACutListingAndADroppedBacklogRecordOneGap(t *testing.T) {
	cursors := historyCursors(maxBacklog)
	delete(cursors, cursorHistory)
	listing := []reply{}
	for page := range maxListPages {
		listing = append(listing, answer(http.StatusOK,
			fmt.Sprintf(`{"messages":[{"id":"m%d"}],"nextPageToken":"p%d"}`, page, page+1)))
	}
	col := collectBacklog(t, cursors, listing, []string{"m0", "m1", "m2", "m3"},
		answer(http.StatusOK, `{"id":"m39","internalDate":"1768377720000"}`))
	want := []core.CollectionGap{
		{Channel: mailGapChannel, From: backlogSince, To: "2026-01-14T08:02:00Z", Reason: core.GapPageLimit},
	}
	if !slices.Equal(col.Gaps, want) {
		t.Errorf("gaps %+v, want %+v", col.Gaps, want)
	}
}

func TestABacklogUnderItsCapRecordsNoGap(t *testing.T) {
	col := collectBacklog(t, historyCursors(maxCollectPages+2),
		[]reply{answer(http.StatusOK, `{"historyId":"21"}`)}, []string{"b0", "b1", "b2", "b3"})
	if len(col.Gaps) != 0 {
		t.Errorf("gaps %+v, want none", col.Gaps)
	}
}
