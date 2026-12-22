package gmail

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

func windowMailJSON(id, internalDate string) string {
	var raw gmailMessage
	_ = json.Unmarshal([]byte(historyMailJSON(id)), &raw)
	raw.InternalDate = internalDate
	encoded, _ := json.Marshal(raw)
	return string(encoded)
}

func TestTheWindowReaderAsksThenFiltersExactlyAndPages(t *testing.T) {
	const from, to = "2026-01-14T08:00:00Z", "2026-01-14T09:00:00Z"
	tok := mailOnlyToken()
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"emailAddress":"camille@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusOK, `{"messages":[{"id":"late"},{"id":"end"}],"nextPageToken":"p2"}`),
		answer(http.StatusOK, windowMailJSON("late", "1768381201000")),
		answer(http.StatusOK, windowMailJSON("end", "1768381200000")),
		answer(http.StatusOK, `{"messages":[{"id":"gone"},{"id":"start"},{"id":"early"}]}`),
		answer(http.StatusNotFound, `{"error":{"status":"NOT_FOUND"}}`),
		answer(http.StatusOK, windowMailJSON("start", "1768377600000")),
		answer(http.StatusOK, windowMailJSON("early", "1768377599000")),
	}}
	acc := openAccount(t, google, &tok, application())
	first, err := acc.PageHistoryWindow(context.Background(), mailGapChannel, from, to, "")
	if err != nil || first.Done || first.Next != "p2" || len(first.Messages) != 1 || first.Messages[0].Ref != "end" {
		t.Fatalf("first page: %+v, %v", first, err)
	}
	asked, err := url.ParseQuery(google.asked[2].query)
	if err != nil || asked.Get("q") != "after:1768377599 before:1768381201 -in:drafts" || asked.Has("pageToken") {
		t.Errorf("first query %q, %v", google.asked[2].query, err)
	}
	second, err := acc.PageHistoryWindow(context.Background(), mailGapChannel, from, to, first.Next)
	if err != nil || !second.Done || second.Next != "" || len(second.Messages) != 1 || second.Messages[0].Ref != "start" ||
		len(second.Channels) != 1 {
		t.Fatalf("second page: %+v, %v", second, err)
	}
	if asked, err = url.ParseQuery(google.asked[5].query); err != nil || asked.Get("pageToken") != "p2" {
		t.Errorf("second query %q, %v", google.asked[5].query, err)
	}
}

func TestTheWindowReaderRefusesAnotherFolder(t *testing.T) {
	tok := mailOnlyToken()
	acc := openAccount(t, &fakeGoogle{}, &tok, application())
	if _, err := acc.PageHistoryWindow(context.Background(), "archive", "", "", ""); err == nil {
		t.Error("an unknown folder is read")
	}
}
