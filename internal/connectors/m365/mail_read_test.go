package m365

import (
	"context"
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestReadMailFromItsRecording(t *testing.T) {
	token := stored(time.Hour)
	tape := contracttest.NewTape(contracttest.LoadExchanges(t, recorded, "testdata/mail.json")...)
	mail, err := openAccount(t, tape, &token, nil).ReadMail(context.Background(), "mail-1=")
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range append(tape.Problems(), contracttest.NormalizationProblems(mail)...) {
		t.Error(problem)
	}
	if mail.Ref != "mail-1=" || mail.ChannelRef != "conversation-1" || mail.InternetMessageID != "<quote@example.com>" ||
		mail.Author != (core.SourcePerson{Name: "Alex Sample", Mail: "alex@example.com"}) || mail.FromOwner ||
		mail.ReceivedAt != "2026-01-14T08:01:02Z" || mail.SourceClass != core.SourceClassPrimary {
		t.Errorf("got %+v", mail)
	}
	if mail.Body != "See the plan\n[image 1]\nThanks" {
		t.Errorf("body %q", mail.Body)
	}
	if !mail.HasAttachments || !slices.Equal(mail.Attachments, []core.SourceFile{{ID: "file-1", Name: "quote.pdf", Type: "application/pdf", Size: 1234}}) ||
		!slices.Equal(mail.Images, []core.SourceFile{{ID: "file-2", Name: "plan.png", Type: "image/png", Size: 10}}) {
		t.Errorf("files %+v, images %+v", mail.Attachments, mail.Images)
	}
	if !slices.Equal(mail.Recipients, []core.SourceRecipient{{Name: "Camille Demo", Mail: "camille.demo@example.com", Role: "to"},
		{Name: "Alex Sample", Mail: "alex@example.com", Role: "cc"}, {Name: "Robin Trial", Mail: "robin@example.com", Role: "cc"}}) {
		t.Errorf("recipients %+v", mail.Recipients)
	}
}

func TestAReferenceThatNoLongerAnswersIsStale(t *testing.T) {
	token := stored(time.Hour)
	reads := map[string]func(*account, string) error{
		"the mail":        func(a *account, ref string) error { _, err := a.ReadMail(context.Background(), ref); return err },
		"its class":       func(a *account, ref string) error { _, err := a.ReadSourceClass(context.Background(), ref); return err },
		"its attachments": func(a *account, ref string) error { _, err := a.ListAttachments(context.Background(), ref); return err },
		"one of them": func(a *account, ref string) error {
			_, err := a.ReadAttachment(context.Background(), core.AttachmentQuery{MessageRef: ref, FileID: "f"})
			return err
		},
	}
	for name, read := range reads {
		provider := &microsoft{answers: []reply{answer(http.StatusNotFound, `{"error":{"code":"ErrorItemNotFound"}}`)}}
		failure := failureOf(t, read(openAccount(t, provider, &token, nil), "moved"))
		if !failure.StaleReference || failure.Status != http.StatusNotFound || failure.RemoteCode != "ErrorItemNotFound" {
			t.Errorf("%s: %+v", name, failure)
		}
		provider = &microsoft{}
		if !failureOf(t, read(openAccount(t, provider, &token, nil), "..")).StaleReference || len(provider.asked) != 0 {
			t.Errorf("%s: a reference to another path makes %d requests", name, len(provider.asked))
		}
		provider = &microsoft{answers: []reply{answer(http.StatusForbidden, `{}`)}}
		if failureOf(t, read(openAccount(t, provider, &token, nil), "closed")).StaleReference {
			t.Errorf("%s: a refusal is told a stale reference", name)
		}
	}
}

func TestAttachmentsWhoseFieldsAreRefusedAreListedBare(t *testing.T) {
	token := stored(time.Hour)
	provider := &microsoft{answers: []reply{answer(http.StatusBadRequest, `{}`),
		answer(http.StatusOK, `{"value":[{"id":"f","name":"a.txt","size":3},{"id":"logo","isInline":true}]}`)}}
	files, err := openAccount(t, provider, &token, nil).ListAttachments(context.Background(), "m/1")
	if err != nil || !slices.Equal(files, []core.SourceFile{{ID: "f", Name: "a.txt", Size: 3}}) {
		t.Errorf("got %+v, %v", files, err)
	}
	if len(provider.asked) != 2 || provider.asked[1].address != graphRoot+"/me/messages/m%2F1/attachments" {
		t.Errorf("asked %d requests", len(provider.asked))
	}
}

func TestSourceClass(t *testing.T) {
	token := stored(time.Hour)
	for class, want := range map[string]string{`"focused"`: core.SourceClassPrimary, `"other"`: core.SourceClassOther, `null`: "", `"new"`: ""} {
		provider := &microsoft{answers: []reply{answer(http.StatusOK, `{"id":"m","inferenceClassification":`+class+`}`)}}
		if got, err := openAccount(t, provider, &token, nil).ReadSourceClass(context.Background(), "m"); err != nil || got != want {
			t.Errorf("%s: got %q, %v", class, got, err)
		}
	}
}

func TestReadConversationLeavesOutWhatIsNotCollected(t *testing.T) {
	box := &mailbox{mails: []testMail{mailNumber(3), mailNumber(2), mailNumber(1), mailIn(4, "JUNK")}}
	messages, err := box.open(t).ReadConversation(context.Background(), core.ChatQuery{Ref: "it's", After: minute(1)})
	if err != nil || len(messages) != 2 || messages[0].Ref != "m2" || messages[1].Ref != "m3" {
		t.Errorf("got %+v, %v", messages, err)
	}

	token := stored(time.Hour)
	provider := &microsoft{answers: []reply{answer(http.StatusOK, `{"value":[]}`), answer(http.StatusOK, `{"id":"owner-1"}`)}}
	if _, err := openAccount(t, provider, &token, nil).ReadConversation(context.Background(), core.ChatQuery{Ref: "it's", Limit: 80}); err != nil {
		t.Fatal(err)
	}
	if want := "$filter=conversationId%20eq%20%27it%27%27s%27&$top=50&$select=" + mailFields; provider.asked[0].query != want {
		t.Errorf("asked %s", provider.asked[0].query)
	}
}

func TestReadConversationReadsEveryPage(t *testing.T) {
	box := &mailbox{mails: mailNumbers(1, 4)}
	messages, err := box.open(t).ReadConversation(context.Background(), core.ChatQuery{Ref: "c", Limit: 2})
	if err != nil || len(messages) != 3 || messages[0].Ref != "m1" || messages[2].Ref != "m3" {
		t.Errorf("got %+v, %v", messages, err)
	}
}

func TestReadConversationFailsPastThePageBound(t *testing.T) {
	box := &mailbox{mails: mailNumbers(1, maxConversationPages+2)}
	messages, err := box.open(t).ReadConversation(context.Background(), core.ChatQuery{Ref: "c", Limit: 1})
	if failure := failureOf(t, err); !strings.Contains(failure.Reason, "exceeded") || messages != nil {
		t.Errorf("got %d messages, %v", len(messages), err)
	}
}

func TestFindMailNeverGuesses(t *testing.T) {
	token := stored(time.Hour)
	provider := &microsoft{answers: []reply{answer(http.StatusOK, `{"value":[{"id":"a"},{"id":"b"},{"id":"c","isDraft":true}]}`)}}
	refs, err := openAccount(t, provider, &token, nil).FindMail(context.Background(), " <1@example.com> ")
	if err != nil || !slices.Equal(refs, []string{"a", "b"}) {
		t.Errorf("got %v, %v", refs, err)
	}
	provider = &microsoft{}
	_, err = openAccount(t, provider, &token, nil).FindMail(context.Background(), " ")
	if _ = failureOf(t, err); len(provider.asked) != 0 {
		t.Error("an empty id is searched")
	}
}

func TestMeetingMails(t *testing.T) {
	for name, c := range map[string]struct {
		mail           graphMail
		kind, response string
	}{
		"a mail":                    {graphMail{Type: typeMail, Subject: "Accepted: lunch"}, "", ""},
		"an invitation":             {graphMail{Type: typeMeetingRequest}, "request", ""},
		"a canceled meeting":        {graphMail{Type: typeMeetingMail, MeetingMessageType: "meetingCancelled"}, "cancel", ""}, //nolint:misspell // the value Graph gives
		"a plain event message":     {graphMail{Type: typeMeetingMail}, "", ""},
		"an answer by its type":     {graphMail{Type: typeMeetingResponse, ResponseType: "tentativelyAccepted"}, "", "tentative"},
		"an answer by its kind":     {graphMail{Type: typeMeetingResponse, MeetingMessageType: "meetingDeclined"}, "", "declined"},
		"an answer by its subject":  {graphMail{Type: typeMeetingResponse, Subject: "Accepted: lunch"}, "", "accepted"},
		"an answer nothing tells":   {graphMail{Type: typeMeetingResponse, Subject: "lunch"}, "", "unknown"},
		"a request that is renewed": {graphMail{Type: typeMeetingMail, MeetingMessageType: "meetingRequest"}, "request", ""},
	} {
		if kind, response := c.mail.meetingType(), c.mail.meetingResponse(); kind != c.kind || response != c.response {
			t.Errorf("%s: %q %q", name, kind, response)
		}
	}
}

const attachedRaw = "From: =?utf-8?q?=C3=89lo=C3=AFse_Test?= <Eloise@example.com>\r\nTo: camille@example.com\r\n" +
	"Date: Tue, 03 Nov 2026 14:30:00 +0100\r\nSubject: =?utf-8?q?Interview_report?=\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=XX\r\n\r\n" +
	"--XX\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHello,\r\nA solid candidate.\r\n" +
	"--XX\r\nContent-Type: application/pdf; name=\"grid.pdf\"\r\nContent-Disposition: attachment; filename=\"grid.pdf\"\r\n" +
	"Content-Transfer-Encoding: base64\r\n\r\naGVsbG8gd29ybGQ=\r\n--XX--\r\n"

func TestAttachedMailIsRead(t *testing.T) {
	read := attachedMail([]byte(attachedRaw))
	if read.Subject != "Interview report" || read.Author.Name != "Éloïse Test" || read.Author.Mail != "eloise@example.com" ||
		read.ReceivedAt != "2026-11-03T13:30:00Z" || !strings.Contains(read.Body, "A solid candidate.") {
		t.Errorf("got %+v", read)
	}
	if !slices.Equal(read.Attachments, []core.SourceFile{{Name: "grid.pdf", Type: "application/pdf", Size: int64(len("hello world"))}}) {
		t.Errorf("files %+v", read.Attachments)
	}
	page := attachedMail([]byte("From: a@example.com\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<style>p{}</style><p>Hi&nbsp;you</p>"))
	if page.Body != "Hi you" || page.HasAttachments {
		t.Errorf("got %+v", page)
	}
	page = attachedMail([]byte("From: a@example.com\r\nContent-Type: text/html; charset=utf-8; x\r\n\r\n<p>Hi</p>"))
	if page.Body != "Hi" {
		t.Errorf("a type with one bad parameter is read as %q", page.Body)
	}
	if empty := attachedMail(nil); empty.Body != "" || empty.HasAttachments {
		t.Errorf("got %+v", empty)
	}
}

func TestReadAttachment(t *testing.T) {
	const item = `{"@odata.type":"#microsoft.graph.itemAttachment","id":"f","name":"Report"}`
	expanded := func(kind string) reply {
		return answer(http.StatusOK, `{"@odata.type":"#microsoft.graph.itemAttachment","id":"f","name":"Report","item":{"@odata.type":"#microsoft.graph.`+kind+`"}}`)
	}
	file := answer(http.StatusOK, `{"@odata.type":"#microsoft.graph.fileAttachment","id":"f","name":"../a.pdf","contentType":"application/pdf","contentBytes":"`+
		base64.StdEncoding.EncodeToString([]byte("hello"))+`"}`)
	token := stored(time.Hour)
	for name, c := range map[string]struct {
		answers  []reply
		maxBytes int64
		named    string // "" for a refusal
		content  string
		reason   string
	}{
		"a file":             {answers: []reply{file}, named: "a.pdf", content: "hello"},
		"a file too large":   {answers: []reply{file}, maxBytes: 4, reason: "beyond the read limit"},
		"an attached mail":   {answers: []reply{answer(http.StatusOK, item), expanded("message"), answer(http.StatusOK, attachedRaw)}, named: "Report.eml", content: attachedRaw},
		"an attached event":  {answers: []reply{answer(http.StatusOK, item), expanded("event")}, reason: "“event”"},
		"an unknown item":    {answers: []reply{answer(http.StatusOK, item), answer(http.StatusOK, item)}, reason: "unknown type"},
		"a link to the file": {answers: []reply{answer(http.StatusOK, `{"@odata.type":"#microsoft.graph.referenceAttachment","id":"f"}`)}, reason: "cloud reference"},
	} {
		provider := &microsoft{answers: c.answers}
		got, err := openAccount(t, provider, &token, nil).ReadAttachment(context.Background(),
			core.AttachmentQuery{MessageRef: "m", FileID: "f=", MaxBytes: c.maxBytes})
		if len(provider.asked) != len(c.answers) || !strings.HasPrefix(provider.asked[0].address, graphRoot+"/me/messages/m/attachments/f%3D") {
			t.Errorf("%s: %d requests", name, len(provider.asked))
		}
		if c.named == "" {
			if failure := failureOf(t, err); !strings.Contains(failure.Reason, c.reason) || failure.StaleReference {
				t.Errorf("%s: %q", name, failure.Reason)
			}
			continue
		}
		if err != nil || got.Name != c.named || string(got.Content) != c.content || (got.Mail != nil) != strings.HasSuffix(c.named, mailSuffix) {
			t.Errorf("%s: %q %q %v", name, got.Name, got.Content, err)
		}
	}
}
