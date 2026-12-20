package m365

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	inbox      = "INBOX"
	ownAddress = "owner@example.com"
)

// testMail is a mail of the mailbox in memory. The n-th mail is the n-th minute of a day: a higher n is more recent.
type testMail struct {
	id, internetID, folder, from, receivedAt string
	draft                                    bool
}

func minute(n int) string { return fmt.Sprintf("2026-11-02T%02d:%02d:00Z", n/60, n%60) }

func mailNumber(n int) testMail {
	return testMail{id: fmt.Sprintf("m%d", n), internetID: fmt.Sprintf("<%d@example.com>", n), folder: inbox,
		from: "other@example.com", receivedAt: minute(n)}
}

func mailIn(n int, folder string) testMail {
	mail := mailNumber(n)
	mail.folder = folder
	return mail
}

func (m testMail) json() map[string]any {
	return map[string]any{"id": m.id, "internetMessageId": m.internetID, "parentFolderId": m.folder, "isDraft": m.draft,
		"receivedDateTime": m.receivedAt, "subject": "s", "conversationId": "c-" + m.id,
		"from": map[string]any{"emailAddress": map[string]any{"name": "X", "address": m.from}},
		"body": map[string]any{"contentType": "text", "content": "t"}}
}

// mailbox answers the reads of a pass as Graph does: pages, the newest first, and the filters the adapter writes.
type mailbox struct {
	mails    []testMail
	children map[string][]string // the folders under a folder
	// fails gives the status to answer a request with, 0 to answer it.
	fails    func(path string, query url.Values) int
	searches int
}

func (b *mailbox) RoundTrip(request *http.Request) (*http.Response, error) {
	path, query := strings.TrimPrefix(request.URL.Path, "/v1.0"), request.URL.Query()
	status, body := http.StatusOK, any(nil)
	if strings.Contains(query.Get("$filter"), "internetMessageId eq") {
		b.searches++
	}
	if b.fails != nil {
		status = b.fails(path, query)
	}
	if status == 0 {
		status = http.StatusOK
	}
	if status == http.StatusOK {
		body = b.answer(path, query)
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Request: request,
		Body: io.NopCloser(strings.NewReader(string(encoded)))}, nil
}

func (b *mailbox) answer(path string, query url.Values) any {
	known := map[string]string{"sentitems": "SENT", "junkemail": "JUNK", "deleteditems": "TRASH"}
	segments := strings.Split(strings.TrimPrefix(path, "/me/"), "/")
	switch {
	case path == "/me":
		return map[string]any{"id": "owner-1", "displayName": "Owner", "mail": ownAddress}
	case segments[0] == "messages" && len(segments) == 1:
		return b.list(query)
	case segments[0] == "mailFolders" && len(segments) == 2:
		id := known[segments[1]]
		return map[string]any{"id": id, "childFolderCount": len(b.children[id])}
	case segments[0] == "mailFolders" && segments[2] == "childFolders":
		folders := []any{}
		for _, id := range b.children[segments[1]] {
			folders = append(folders, map[string]any{"id": id, "childFolderCount": len(b.children[id])})
		}
		return map[string]any{"value": folders}
	case segments[0] == "mailFolders" && segments[2] == "messages":
		return map[string]any{"value": b.encoded(func(mail testMail) bool { return mail.folder == segments[1] })}
	}
	return map[string]any{"value": []any{}}
}

func (b *mailbox) encoded(keep func(testMail) bool) []any {
	sorted := slices.Clone(b.mails)
	slices.SortStableFunc(sorted, func(x, y testMail) int { return strings.Compare(y.receivedAt, x.receivedAt) })
	out := []any{}
	for _, mail := range sorted {
		if keep(mail) {
			out = append(out, mail.json())
		}
	}
	return out
}

func (b *mailbox) list(query url.Values) any {
	filter := query.Get("$filter")
	before, bounded := strings.CutPrefix(filter, "receivedDateTime le ")
	wanted, searched := strings.CutPrefix(filter, "internetMessageId eq ")
	mails := b.encoded(func(mail testMail) bool {
		return (!bounded || mail.receivedAt <= before) && (!searched || "'"+mail.internetID+"'" == wanted)
	})
	top, _ := strconv.Atoi(query.Get("$top"))
	skip, _ := strconv.Atoi(query.Get("$skip"))
	end := min(skip+top, len(mails))
	answer := map[string]any{"value": mails[min(skip, end):end]}
	if end < len(mails) {
		next := url.Values{"$top": {strconv.Itoa(top)}, "$skip": {strconv.Itoa(end)}, "$filter": {filter}}
		answer["@odata.nextLink"] = graphRoot + "/me/messages?" + next.Encode()
	}
	return answer
}

// open opens a connector on the mailbox, with a valid token.
func (b *mailbox) open(t *testing.T) *account {
	t.Helper()
	token := stored(time.Hour)
	return openAccount(t, b, &token, nil)
}
