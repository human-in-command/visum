// Pure unit tests for IMAP dry-run planned requests (`MailRequests`).

package imap

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestAdapterMailRequests(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	a := &Adapter{tr: tr}
	req := core.MailRequestsRequest{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{"to@example.test"}, Cc: []string{"cc@example.test"}},
		Subject:    "Hello",
		Files:      []core.MailFile{{Name: "a.txt", Size: 12}},
	}
	createCalls := a.MailRequests(req)
	if len(createCalls) != 1 {
		t.Fatalf("create calls = %d, want 1", len(createCalls))
	}
	if got, _ := createCalls[0].Get("methode"); got.Text != "IMAP APPEND / SMTP SEND" { //nolint:misspell // internal key shared with Python
		t.Errorf("method = %q", got.Text)
	}
	req.Operation = core.MailReply
	replyCalls := a.MailRequests(req)
	if len(replyCalls) != 2 {
		t.Fatalf("reply calls = %d, want 2", len(replyCalls))
	}
	if got, _ := replyCalls[0].Get("methode"); got.Text != "IMAP FETCH" { //nolint:misspell // internal key shared with Python
		t.Errorf("first reply call = %q", got.Text)
	}
}
