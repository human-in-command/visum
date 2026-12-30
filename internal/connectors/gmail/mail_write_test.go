package gmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/mail"
	"net/textproto"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

func permittedMail(t *testing.T, action, targetRef string) core.WriteAuthorization {
	t.Helper()
	auth, err := contracttest.Authorize(action, targetRef)
	if err != nil {
		t.Fatal(err)
	}
	return auth
}

func writingAccount(t *testing.T, direct bool, answers ...reply) (*testAccount, *fakeGoogle) {
	t.Helper()
	cfg := application()
	if direct {
		cfg[settingSendMode] = directSendValue
	}
	google := &fakeGoogle{answers: answers}
	tok := stored(time.Hour)
	return openAccount(t, google, &tok, cfg), google
}

func simpleMailWrite() core.MailWrite {
	return core.MailWrite{
		Operation:  core.MailCreate,
		Subject:    "Plan",
		HTMLBody:   "<p>Plan</p>",
		Recipients: core.MailRecipients{To: []string{"alex@example.test"}},
	}
}

func rawDraftReply(t *testing.T, to, cc, bcc []string, subject, htmlBody string, files ...core.OutgoingFile) reply {
	t.Helper()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := buildOutgoingMIME(outgoingMIMEInput{
		To:       to,
		Cc:       cc,
		Bcc:      bcc,
		Subject:  subject,
		HTMLBody: htmlBody,
		Files:    files,
	}, tr)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{
		"id": "d-1",
		"message": map[string]any{
			"id":  "m-d1",
			"raw": base64.RawURLEncoding.EncodeToString(raw),
		},
	})
	return answer(http.StatusOK, string(payload))
}

func askedMethods(google *fakeGoogle) []string {
	out := make([]string, len(google.asked))
	for i, req := range google.asked {
		path, _, _ := strings.Cut(strings.TrimPrefix(req.address, gmailRoot), "?")
		out[i] = req.method + " " + path
	}
	return out
}

func TestSendChatAndAuthorizationsRefusedWithoutNetwork(t *testing.T) {
	ctx := context.Background()
	acc, google := writingAccount(t, true)
	chatAuth := permittedMail(t, core.PreflightActionMessage, "chat-1")
	mailAuth := permittedMail(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate))

	if _, err := acc.SendChat(ctx, chatAuth, core.ChatMessageWrite{ChatRef: "chat-1", Body: "Hi"}); failureOf(t, err).Code != core.CodeExternal {
		t.Fatalf("expected CodeExternal for SendChat, got %v", err)
	}
	if _, err := acc.SendChat(ctx, mailAuth, core.ChatMessageWrite{ChatRef: "chat-1", Body: "Hi"}); err == nil {
		t.Fatal("expected authorization refusal for SendChat")
	}
	if _, err := acc.SendOwnerMail(ctx, chatAuth, core.OwnerMailWrite{Subject: "S", Text: "B"}); err == nil {
		t.Fatal("expected authorization refusal for SendOwnerMail")
	}
	if _, err := acc.WriteMail(ctx, core.WriteAuthorization{}, simpleMailWrite()); err == nil {
		t.Fatal("expected authorization refusal for WriteMail")
	}
	if len(google.asked) != 0 {
		t.Fatalf("expected 0 network calls, got %v", askedMethods(google))
	}
}

func TestDraftModeBlocksDirectSendAndAllowsDraftOnly(t *testing.T) {
	ctx := context.Background()
	acc, google := writingAccount(t, false)
	ownerAuth := permittedMail(t, core.PreflightActionMail, core.WriteOwnerMailRef)
	createAuth := permittedMail(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate))

	if _, err := acc.SendOwnerMail(ctx, ownerAuth, core.OwnerMailWrite{Subject: "S", Text: "B"}); failureOf(t, err).Code != core.CodeExternal {
		t.Fatalf("expected draft mode refusal for SendOwnerMail, got %v", err)
	}
	if _, err := acc.WriteMail(ctx, createAuth, simpleMailWrite()); failureOf(t, err).Code != core.CodeExternal {
		t.Fatalf("expected draft mode refusal for WriteMail, got %v", err)
	}
	if len(google.asked) != 0 {
		t.Fatalf("expected 0 network calls in draft mode, got %v", askedMethods(google))
	}

	draftAcc, draftGoogle := writingAccount(
		t,
		false,
		answer(http.StatusOK, `{"id":"d-1"}`),
		rawDraftReply(t, []string{"alex@example.test"}, nil, nil, "Plan", "<p>Plan</p>"),
	)
	draftMail := simpleMailWrite()
	draftMail.DraftOnly = true
	receipt, err := draftAcc.WriteMail(ctx, createAuth, draftMail)
	if err != nil {
		t.Fatalf("DraftOnly WriteMail failed: %v", err)
	}
	if receipt.DraftRef != "d-1" || receipt.MessageRef != "" || receipt.Verified.Subject != "Plan" {
		t.Fatalf("unexpected draft receipt: %+v", receipt)
	}
	if got := askedMethods(draftGoogle); !slices.Equal(got, []string{"POST /drafts", "GET /drafts/d-1"}) {
		t.Fatalf("unexpected calls for DraftOnly: %v", got)
	}
}

func TestMailValidationRefusedBeforeNetworkCall(t *testing.T) {
	ctx := context.Background()
	createAuth := permittedMail(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate))

	cases := map[string]func(*core.MailWrite){
		"unreadable recipient": func(m *core.MailWrite) { m.Recipients.Cc = []string{"alex at example"} },
		"no primary recipient": func(m *core.MailWrite) { m.Recipients = core.MailRecipients{Cc: []string{"alex@example.test"}} },
		"unknown operation":    func(m *core.MailWrite) { m.Operation = "ping" },
		"header newline":       func(m *core.MailWrite) { m.Subject = "Hello\r\nBcc: spy@example.test" },
		"inline non-image": func(m *core.MailWrite) {
			m.Files = []core.OutgoingFile{{Name: "note.txt", Type: "text/plain", ContentID: "c1", Content: []byte("hi")}}
		},
		"message too big": func(m *core.MailWrite) {
			m.Files = []core.OutgoingFile{{Name: "big.bin", Type: "application/octet-stream", Content: make([]byte, maxMIMEMessageBytes+1)}}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			auth := createAuth
			mail := simpleMailWrite()
			mutate(&mail)
			if mail.Operation != core.MailCreate {
				auth = permittedMail(t, core.PreflightActionMail, core.WriteMailRef(mail.Operation))
			}
			acc, google := writingAccount(t, true)
			_, err := acc.WriteMail(ctx, auth, mail)
			if failureOf(t, err).Code != core.CodeExternal || core.WriteMayHaveLeft(err) {
				t.Fatalf("expected certain CodeExternal, got %v", err)
			}
			if len(google.asked) != 0 {
				t.Fatalf("expected 0 network calls, got %v", askedMethods(google))
			}
		})
	}
}

func TestDraftVerificationFailuresDeleteDraftAndNeverSend(t *testing.T) {
	ctx := context.Background()
	auth := permittedMail(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate))

	cases := map[string]struct {
		answers []reply
		asked   []string
		gaps    bool
		deleted bool
	}{
		"reread forbidden": {
			answers: []reply{answer(http.StatusOK, `{"id":"d-1"}`), answer(http.StatusForbidden, `{}`), answer(http.StatusNoContent, "")},
			asked:   []string{"POST /drafts", "GET /drafts/d-1", "DELETE /drafts/d-1"},
			deleted: true,
		},
		"recipient mismatch": {
			answers: []reply{
				answer(http.StatusOK, `{"id":"d-1"}`),
				rawDraftReply(t, []string{"kim@example.test"}, nil, nil, "Plan", "<p>Plan</p>"),
				answer(http.StatusNoContent, ""),
			},
			asked:   []string{"POST /drafts", "GET /drafts/d-1", "DELETE /drafts/d-1"},
			gaps:    true,
			deleted: true,
		},
		"extra bcc in draft": {
			answers: []reply{
				answer(http.StatusOK, `{"id":"d-1"}`),
				rawDraftReply(t, []string{"alex@example.test"}, nil, []string{"spy@example.test"}, "Plan", "<p>Plan</p>"),
				answer(http.StatusNoContent, ""),
			},
			asked:   []string{"POST /drafts", "GET /drafts/d-1", "DELETE /drafts/d-1"},
			gaps:    true,
			deleted: true,
		},
		"attachment mismatch": {
			answers: []reply{
				answer(http.StatusOK, `{"id":"d-1"}`),
				rawDraftReply(t, []string{"alex@example.test"}, nil, nil, "Plan", "<p>Plan</p>",
					core.OutgoingFile{Name: "other.pdf", Type: "application/pdf", Content: []byte("pdf")}),
				answer(http.StatusNoContent, ""),
			},
			asked:   []string{"POST /drafts", "GET /drafts/d-1", "DELETE /drafts/d-1"},
			gaps:    true,
			deleted: true,
		},
		"subject mismatch delete fails": {
			answers: []reply{
				answer(http.StatusOK, `{"id":"d-1"}`),
				rawDraftReply(t, []string{"alex@example.test"}, nil, nil, "Other", "<p>Plan</p>"),
				answer(http.StatusForbidden, `{}`),
			},
			asked:   []string{"POST /drafts", "GET /drafts/d-1", "DELETE /drafts/d-1"},
			deleted: false,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			acc, google := writingAccount(t, true, tc.answers...)
			_, err := acc.WriteMail(ctx, auth, simpleMailWrite())
			failure := failureOf(t, err)
			if core.WriteMayHaveLeft(err) || (len(failure.Gaps) > 0) != tc.gaps ||
				failure.Leftover != (core.ConnectorLeftover{DraftRef: "d-1", DraftDeleted: tc.deleted}) {
				t.Fatalf("unexpected failure %+v", failure)
			}
			if got := askedMethods(google); !slices.Equal(got, tc.asked) {
				t.Fatalf("asked %v, want %v", got, tc.asked)
			}
		})
	}
}

func TestSendDraftUncertainVsCertainFailure(t *testing.T) {
	ctx := context.Background()
	auth := permittedMail(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate))

	for name, tc := range map[string]struct {
		status    int
		uncertain bool
		code      string
		asked     []string
	}{
		"server error keeps draft": {
			status:    http.StatusServiceUnavailable,
			uncertain: true,
			code:      core.CodeWriteUncertain,
			asked:     []string{"POST /drafts", "GET /drafts/d-1", "POST /drafts/send"},
		},
		"refusal deletes draft": {
			status:    http.StatusForbidden,
			uncertain: false,
			code:      core.CodeExternal,
			asked:     []string{"POST /drafts", "GET /drafts/d-1", "POST /drafts/send", "DELETE /drafts/d-1"},
		},
		"unauthorized is never retried": {
			status:    http.StatusUnauthorized,
			uncertain: false,
			code:      core.CodeAuthRequired,
			asked:     []string{"POST /drafts", "GET /drafts/d-1", "POST /drafts/send", "DELETE /drafts/d-1"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			acc, google := writingAccount(
				t,
				true,
				answer(http.StatusOK, `{"id":"d-1"}`),
				rawDraftReply(t, []string{"alex@example.test"}, nil, nil, "Plan", "<p>Plan</p>"),
				answer(tc.status, `{}`),
				answer(http.StatusNoContent, ""),
			)
			_, err := acc.WriteMail(ctx, auth, simpleMailWrite())
			failure := failureOf(t, err)
			if failure.Code != tc.code || core.WriteMayHaveLeft(err) != tc.uncertain ||
				failure.Leftover != (core.ConnectorLeftover{DraftRef: "d-1", DraftDeleted: !tc.uncertain}) {
				t.Fatalf("got %+v", failure)
			}
			if got := askedMethods(google); !slices.Equal(got, tc.asked) {
				t.Fatalf("asked %v, want %v", got, tc.asked)
			}
		})
	}
}

func TestReplyThreadingAndForwardEscaping(t *testing.T) {
	ctx := context.Background()
	origMsg, _ := json.Marshal(gmailMessage{
		ID:       "m-orig",
		ThreadID: "thread-orig",
		Payload: &gmailPart{
			PartID:   "0",
			MimeType: "text/plain",
			Headers: []gmailHeader{
				{Name: "From", Value: "Alex <alex@example.test>"},
				{Name: "To", Value: "camille@example.test"},
				{Name: "Date", Value: "Thu, 15 Jan 2026 09:30:00 +0000"},
				{Name: "Subject", Value: "Quote"},
				{Name: "Message-ID", Value: "<orig@example.test>"},
				{Name: "References", Value: "<root@example.test>"},
			},
			Body: &gmailBody{Size: 15, Data: b64url("<script>x</script>")},
		},
	})

	acc, google := writingAccount(
		t,
		true,
		answer(http.StatusOK, string(origMsg)),
		answer(http.StatusOK, `{"id":"d-1"}`),
		rawDraftReply(t, []string{"alex@example.test"}, nil, nil, "Re: Quote", "<p>Ok</p>"),
		answer(http.StatusOK, `{"id":"m-sent"}`),
	)
	_, err := acc.WriteMail(ctx, permittedMail(t, core.PreflightActionMail, core.WriteMailRef(core.MailReply)), core.MailWrite{
		Operation:   core.MailReply,
		OriginalRef: "m-orig",
		Recipients:  core.MailRecipients{To: []string{"alex@example.test"}},
		HTMLBody:    "<p>Ok</p>",
	})
	if err != nil {
		t.Fatalf("reply failed: %v", err)
	}
	var createPayload struct {
		Message struct {
			Raw      string `json:"raw"`
			ThreadID string `json:"threadId"`
		} `json:"message"`
	}
	if json.Unmarshal([]byte(google.asked[1].body), &createPayload) != nil {
		t.Fatal("invalid draft payload")
	}
	if createPayload.Message.ThreadID != "thread-orig" {
		t.Fatalf("expected threadId thread-orig, got %q", createPayload.Message.ThreadID)
	}
	rawBytes, _ := decodeBase64URL(createPayload.Message.Raw)
	parsedMsg, err := mail.ReadMessage(strings.NewReader(string(rawBytes)))
	if err != nil {
		t.Fatal(err)
	}
	if parsedMsg.Header.Get("In-Reply-To") != "<orig@example.test>" ||
		parsedMsg.Header.Get("References") != "<root@example.test> <orig@example.test>" {
		t.Fatalf("unexpected reply headers: %v", parsedMsg.Header)
	}

	acc2, google2 := writingAccount(
		t,
		true,
		answer(http.StatusOK, string(origMsg)),
		answer(http.StatusOK, `{"id":"d-1"}`),
		rawDraftReply(t, []string{"alex@example.test"}, nil, nil, "New Subject", "<p>Ok</p>"),
		answer(http.StatusOK, `{"id":"m-sent"}`),
	)
	_, err = acc2.WriteMail(ctx, permittedMail(t, core.PreflightActionMail, core.WriteMailRef(core.MailReply)), core.MailWrite{
		Operation:   core.MailReply,
		OriginalRef: "m-orig",
		Subject:     "New Subject",
		Recipients:  core.MailRecipients{To: []string{"alex@example.test"}},
		HTMLBody:    "<p>Ok</p>",
	})
	if err != nil {
		t.Fatalf("reply with new subject failed: %v", err)
	}
	createPayload.Message.ThreadID = ""
	if json.Unmarshal([]byte(google2.asked[1].body), &createPayload) != nil || createPayload.Message.ThreadID != "" {
		t.Fatalf("expected empty threadId when subject changes, got %q", createPayload.Message.ThreadID)
	}

	acc3, google3 := writingAccount(
		t,
		true,
		answer(http.StatusOK, string(origMsg)),
		answer(http.StatusOK, `{"id":"d-1"}`),
		rawDraftReply(t, []string{"alex@example.test"}, nil, nil, "TR: Quote", "<p>FYI</p>"),
		answer(http.StatusOK, `{"id":"m-sent"}`),
	)
	_, err = acc3.WriteMail(ctx, permittedMail(t, core.PreflightActionMail, core.WriteMailRef(core.MailForward)), core.MailWrite{
		Operation:   core.MailForward,
		OriginalRef: "m-orig",
		Recipients:  core.MailRecipients{To: []string{"alex@example.test"}},
		HTMLBody:    "<p>FYI</p>",
	})
	if err != nil {
		t.Fatalf("forward failed: %v", err)
	}
	_ = json.Unmarshal([]byte(google3.asked[1].body), &createPayload)
	fwdBytes, _ := decodeBase64URL(createPayload.Message.Raw)
	fwdHTML := extractHTMLPart(t, fwdBytes)
	if strings.Contains(fwdHTML, "<script>") || !strings.Contains(fwdHTML, "&lt;script&gt;x&lt;/script&gt;") {
		t.Fatalf("expected escaped script in forwarded HTML part, got %q", fwdHTML)
	}

	acc4, _ := writingAccount(t, true, answer(http.StatusOK, string(origMsg)))
	_, err = acc4.WriteMail(ctx, permittedMail(t, core.PreflightActionMail, core.WriteMailRef(core.MailForward)), core.MailWrite{
		Operation:     core.MailForward,
		OriginalRef:   "m-orig",
		Recipients:    core.MailRecipients{To: []string{"alex@example.test"}},
		OriginalFiles: []core.SourceFile{{Name: "missing.pdf", Size: 10}},
	})
	if failureOf(t, err).Code != core.CodeExternal || len(failureOf(t, err).Gaps) == 0 {
		t.Fatalf("expected Gaps on missing original attachment, got %v", err)
	}
}

func TestBuildAndParseMIMEUTF8AndAttachments(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := buildOutgoingMIME(outgoingMIMEInput{
		To:       []string{"alex@example.test"},
		Cc:       []string{"camille@example.test"},
		Bcc:      []string{"robin@example.test"},
		Subject:  "Devis été",
		HTMLBody: `<p>Bonjour</p><img src="cid:img@1">`,
		Files: []core.OutgoingFile{
			{Name: "devis-été.pdf", Type: "application/pdf", Content: []byte("%PDF-1.4")},
			{Name: "note.txt", Type: "text/plain", Content: []byte("plain")},
			{Name: "logo.png", Type: "image/png", ContentID: "img@1", Content: []byte("pngdata")},
		},
	}, tr)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseDraftMIME(raw)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Subject != "Devis été" ||
		!slices.Equal(parsed.To, []string{"alex@example.test"}) ||
		!slices.Equal(parsed.Cc, []string{"camille@example.test"}) ||
		!slices.Equal(parsed.Bcc, []string{"robin@example.test"}) {
		t.Fatalf("unexpected parsed headers: %+v", parsed)
	}
	if len(parsed.Files) != 2 || parsed.Files[0].Name != "devis-été.pdf" || parsed.Files[0].Size != 8 ||
		parsed.Files[1].Name != "note.txt" || parsed.Files[1].Size != 5 {
		t.Fatalf("unexpected parsed files: %+v", parsed.Files)
	}
	if len(parsed.Images) != 1 || parsed.Images[0].ContentID != "img@1" || parsed.Images[0].Size != 7 {
		t.Fatalf("unexpected parsed images: %+v", parsed.Images)
	}
}

func TestParseDraftMIMEBoundsMultipartDepth(t *testing.T) {
	var deepBuf bytes.Buffer
	deepWriter := multipart.NewWriter(&deepBuf)
	deepPart, err := deepWriter.CreatePart(textproto.MIMEHeader{
		"Content-Type":        {`text/plain; name="deep.txt"`},
		"Content-Disposition": {`attachment; filename="deep.txt"`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deepPart.Write([]byte("deep")); err != nil {
		t.Fatal(err)
	}
	if err := deepWriter.Close(); err != nil {
		t.Fatal(err)
	}

	currentCT := "multipart/mixed; boundary=" + deepWriter.Boundary()
	currentBody := deepBuf.Bytes()
	for i := 0; i < maxPartDepth+1; i++ {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		part, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type": {currentCT},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(currentBody); err != nil {
			t.Fatal(err)
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		currentCT = "multipart/mixed; boundary=" + mw.Boundary()
		currentBody = buf.Bytes()
	}

	var rootBuf bytes.Buffer
	rootWriter := multipart.NewWriter(&rootBuf)
	shallowPart, err := rootWriter.CreatePart(textproto.MIMEHeader{
		"Content-Type":        {`text/plain; name="shallow.txt"`},
		"Content-Disposition": {`attachment; filename="shallow.txt"`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shallowPart.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	nestedPart, err := rootWriter.CreatePart(textproto.MIMEHeader{
		"Content-Type": {currentCT},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nestedPart.Write(currentBody); err != nil {
		t.Fatal(err)
	}
	if err := rootWriter.Close(); err != nil {
		t.Fatal(err)
	}

	raw := append(
		[]byte("Subject: Deep draft\r\nContent-Type: multipart/mixed; boundary="+rootWriter.Boundary()+"\r\nMIME-Version: 1.0\r\n\r\n"),
		rootBuf.Bytes()...,
	)
	parsed, err := parseDraftMIME(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Files) != 1 || parsed.Files[0].Name != "shallow.txt" {
		t.Fatalf("expected only shallow.txt, got %+v", parsed.Files)
	}
}

func extractHTMLPart(t *testing.T, rawMIME []byte) string {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(rawMIME))
	if err != nil {
		t.Fatalf("read mime: %v", err)
	}
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || params["boundary"] == "" {
		t.Fatalf("expected multipart alternative, got %q (%v)", msg.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			t.Fatalf("next mime part: %v", nextErr)
		}
		body, readErr := io.ReadAll(part)
		_ = part.Close()
		if readErr != nil {
			t.Fatalf("read mime part: %v", readErr)
		}
		mt, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		if strings.EqualFold(mt, "text/html") {
			return string(wire.DecodeTransfer(body, part.Header.Get("Content-Transfer-Encoding")))
		}
	}
	t.Fatal("text/html part not found")
	return ""
}
