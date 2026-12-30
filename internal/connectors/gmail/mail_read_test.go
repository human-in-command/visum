package gmail

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestSearchMailSkipsDiscardedAndVanishedMails(t *testing.T) {
	mail := func(id, label string) string {
		raw, err := json.Marshal(gmailMessage{
			ID:           id,
			ThreadID:     "t-" + id,
			LabelIDs:     []string{label},
			InternalDate: "1768377662000",
			Payload: &gmailPart{
				PartID:   "0",
				MimeType: "text/plain",
				Headers:  []gmailHeader{{Name: "From", Value: "alex@example.test"}},
				Body:     &gmailBody{Size: 5, Data: b64url("hello")},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"messages":[{"id":"draft"},{"id":"spam"},{"id":"trash"},{"id":"gone"},{"id":"kept"}]}`),
		answer(http.StatusOK, mail("draft", "DRAFT")),
		answer(http.StatusOK, mail("spam", "SPAM")),
		answer(http.StatusOK, mail("trash", "TRASH")),
		answer(http.StatusNotFound, `{"error":{"status":"NOT_FOUND"}}`),
		answer(http.StatusOK, mail("kept", "INBOX")),
		answer(http.StatusOK, `{"emailAddress":"camille@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
	}}
	tok := stored(time.Hour)
	acc := openAccount(t, google, &tok, application())
	msgs, err := acc.SearchMail(context.Background(), "hello", 10)
	if err != nil {
		t.Fatalf("SearchMail: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Ref != "kept" {
		t.Errorf("got %+v", msgs)
	}
}
