package imap

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const (
	testIMAPPassword = "synthetic-imap-password-value"
	testSMTPPassword = "synthetic-smtp-password-value"
)

func buildTestMail(from, to, subject, body, mid, irt, refs string, attachName string, attachData []byte) []byte {
	var b strings.Builder
	b.WriteString("From: " + from + "\r\n")
	b.WriteString("To: " + to + "\r\n")
	b.WriteString("Subject: " + subject + "\r\n")
	b.WriteString("Date: Thu, 15 Jan 2026 09:30:00 +0000\r\n")
	b.WriteString("Message-ID: " + mid + "\r\n")
	if irt != "" {
		b.WriteString("In-Reply-To: " + irt + "\r\n")
	}
	if refs != "" {
		b.WriteString("References: " + refs + "\r\n")
	}
	if attachName == "" {
		b.WriteString("Content-Type: text/plain; charset=\"utf-8\"\r\n\r\n")
		b.WriteString(body)
		return []byte(b.String())
	}
	raw, _ := BuildMIME(BuildMIMEInput{
		From:         from,
		To:           []string{to},
		Subject:      subject,
		HTMLBody:     "<p>" + body + "</p>",
		Files:        []core.OutgoingFile{{Name: attachName, Type: "application/pdf", Content: attachData}},
		ExtraHeaders: map[string]string{"In-Reply-To": irt, "References": refs},
		Date:         contracttest.Now,
	})
	// Preserve caller's synthetic Message-ID so FindMail tests match reliably.
	idx := bytes.Index(raw, []byte("Message-ID: "))
	if idx >= 0 {
		end := bytes.Index(raw[idx:], []byte("\r\n"))
		if end >= 0 {
			var replaced bytes.Buffer
			replaced.Write(raw[:idx])
			replaced.WriteString("Message-ID: " + mid)
			replaced.Write(raw[idx+end:])
			return replaced.Bytes()
		}
	}
	return raw
}

func seedFakeServer(t *testing.T) *fakeMailServer {
	t.Helper()
	srv := newFakeMailServer(t, "owner@company.example", testIMAPPassword, "owner@company.example", testSMTPPassword)
	m1 := buildTestMail(
		"Claire <claire@partner.example>",
		"owner@company.example",
		"Contract Q1",
		"Hello, here is the contract.",
		"<m1@partner.example>", "", "",
		"contract.pdf", []byte("%PDF-1.4 content"),
	)
	m2 := buildTestMail(
		"owner@company.example",
		"claire@partner.example",
		"Re: Contract Q1",
		"Received, reviewing tomorrow.",
		"<m2@company.example>", "<m1@partner.example>", "<m1@partner.example>",
		"", nil,
	)
	srv.mailboxes["INBOX"] = map[int][]byte{10: m1, 11: m2}
	return srv
}

func baseIMAPSettings(sendMode string) map[string]string {
	return map[string]string{
		"IMAP_HOST":        "imap.example.test",
		"IMAP_PORT":        "993",
		"IMAP_USER":        "owner@company.example",
		"IMAP_PASSWORD":    testIMAPPassword,
		"SMTP_HOST":        "smtp.example.test",
		"SMTP_PORT":        "465",
		"SMTP_PASSWORD":    testSMTPPassword,
		"IMAP_SENT_FOLDER": "Sent",
		"ENVOI":            sendMode,
	}
}

func TestContractSuiteDraftAndDirect(t *testing.T) {
	for _, mode := range []string{"brouillon", "direct"} {
		t.Run("mode_"+mode, func(t *testing.T) {
			srv := seedFakeServer(t)
			factory := NewFactory(WithDialer(srv.dial), WithTLSConfig(srv.tlsConfigFor), WithTimeout(3*time.Second))
			settings := baseIMAPSettings(mode)
			writes := []contracttest.WriteCase{
				{
					Name:      "create draft",
					Action:    core.PreflightActionMail,
					TargetRef: core.WriteMailRef(core.MailCreate),
					Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
						writer, err := connectors.Ability[core.ConnectorMailWrite](c, "creer_mail", nil)
						if err != nil {
							return nil, err
						}
						return writer.WriteMail(ctx, auth, core.MailWrite{
							Operation:  core.MailCreate,
							Recipients: core.MailRecipients{To: []string{"claire@partner.example"}},
							Subject:    "Draft check",
							HTMLBody:   "<p>Hello</p>",
							DraftOnly:  true,
						})
					},
				},
			}
			if mode == "direct" {
				writes = append(writes,
					contracttest.WriteCase{
						Name:      "send direct mail with bcc",
						Action:    core.PreflightActionMail,
						TargetRef: core.WriteMailRef(core.MailCreate),
						Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
							writer, err := connectors.Ability[core.ConnectorMailWrite](c, "creer_mail", nil)
							if err != nil {
								return nil, err
							}
							return writer.WriteMail(ctx, auth, core.MailWrite{
								Operation: core.MailCreate,
								Recipients: core.MailRecipients{
									To:  []string{"claire@partner.example"},
									Bcc: []string{"archive@company.example"},
								},
								Subject:   "Direct check",
								HTMLBody:  "<p>Sent</p>",
								DraftOnly: false,
							})
						},
					},
					contracttest.WriteCase{
						Name:      "send owner mail",
						Action:    core.PreflightActionMail,
						TargetRef: core.WriteOwnerMailRef,
						Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
							writer, err := connectors.Ability[core.ConnectorWrite](c, "", nil)
							if err != nil {
								return nil, err
							}
							return writer.SendOwnerMail(ctx, auth, core.OwnerMailWrite{
								Subject: "Reminder",
								Text:    "Check contract",
							})
						},
					},
				)
			}

			contracttest.Run(t, contracttest.Suite{
				Name:           Name,
				Factory:        factory,
				Settings:       settings,
				SecretSettings: []string{"IMAP_PASSWORD", "SMTP_PASSWORD"},
				Effects:        srv.effects,
				Reads: []contracttest.ReadCase{
					{
						Name: "rights",
						Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Rights(ctx) },
						Check: func(t *testing.T, v any) {
							rights := v.(core.ConnectorRights)
							if !rights.Valid {
								t.Errorf("expected valid rights, got %+v", rights)
							}
						},
					},
					{
						Name: "collect",
						Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
							return c.Collect(ctx, core.CollectRequest{})
						},
						Check: func(t *testing.T, v any) {
							col := v.(core.Collection)
							if !col.FirstPass || len(col.Messages) != 2 || len(col.Channels) != 1 {
								t.Errorf("unexpected collection: first=%t msgs=%d ch=%d", col.FirstPass, len(col.Messages), len(col.Channels))
							}
						},
					},
					{
						Name: "read mail",
						Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.ReadMail(ctx, "INBOX:10") },
					},
					{
						Name: "search mail",
						Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
							searcher, err := connectors.Ability[core.ConnectorMailSearch](c, "chercher_mails", nil)
							if err != nil {
								return nil, err
							}
							return searcher.SearchMail(ctx, "contract", 10)
						},
					},
					{
						Name: "read attachment",
						Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
							return c.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "INBOX:10", FileID: "part-1"})
						},
						Check: func(t *testing.T, v any) {
							att := v.(core.AttachmentContent)
							if att.Name != "contract.pdf" || string(att.Content) != "%PDF-1.4 content" {
								t.Errorf("unexpected attachment: %+v", att)
							}
						},
					},
				},
				Writes: writes,
			})
		})
	}
}

func TestRegisterAndSettingsValidation(t *testing.T) {
	registry := connectors.NewRegistry()
	if err := Register(registry, nil); err != nil {
		t.Fatalf("register imap: %v", err)
	}
	if err := Register(registry, nil); err == nil {
		t.Error("duplicate registration must fail")
	}
	env := connectors.Environment{
		Secrets: contracttest.Secrets{Name: `{"IMAP_HOST":"imap.example.test","IMAP_USER":"u@example.test","IMAP_PASSWORD":"` + testIMAPPassword + `"}`},
		Clock:   contracttest.Clock{},
	}
	connector, err := registry.Open(Name, env)
	if err != nil {
		t.Fatalf("open imap: %v", err)
	}
	if formatted := fmt.Sprintf("%+v %#v", connector, connector); strings.Contains(formatted, testIMAPPassword) {
		t.Error("formatted connector leaked password")
	}

	for name, raw := range map[string]string{
		"empty":        `{}`,
		"missing pass": `{"IMAP_HOST":"imap.example.test","IMAP_USER":"u@example.test"}`,
		"bad port":     `{"IMAP_HOST":"imap.example.test","IMAP_USER":"u@example.test","IMAP_PASSWORD":"pw","IMAP_PORT":"abc"}`,
		"port 0":       `{"IMAP_HOST":"imap.example.test","IMAP_USER":"u@example.test","IMAP_PASSWORD":"pw","IMAP_PORT":"0"}`,
	} {
		_, err := Open(connectors.Environment{Secrets: contracttest.Secrets{Name: raw}})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Exit() != core.ExitAuth {
			t.Errorf("%s: got %v, want exit 7", name, err)
		}
	}
}

func TestTLSModesSTARTTLSAndUntrustedCertRefused(t *testing.T) {
	srv := seedFakeServer(t)
	srv.imapImplicitTLS = false
	srv.smtpImplicitTLS = false

	settings := baseIMAPSettings("direct")
	settings["IMAP_SSL"] = "starttls"
	settings["IMAP_PORT"] = "143"
	settings["SMTP_SSL"] = "starttls"
	settings["SMTP_PORT"] = "587"
	encoded, _ := json.Marshal(settings)

	factory := NewFactory(WithDialer(srv.dial), WithTLSConfig(srv.tlsConfigFor), WithTimeout(3*time.Second))
	conn, err := factory(connectors.Environment{
		Secrets: contracttest.Secrets{Name: string(encoded)},
		Clock:   contracttest.Clock{},
	})
	if err != nil {
		t.Fatalf("open starttls: %v", err)
	}
	if _, err := conn.ReadMail(context.Background(), "INBOX:10"); err != nil {
		t.Fatalf("read over starttls: %v", err)
	}
	auth, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	writer := conn.(core.ConnectorMailWrite)
	if _, err := writer.WriteMail(context.Background(), auth, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{"claire@partner.example"}},
		Subject:    "STARTTLS send",
		HTMLBody:   "<p>ok</p>",
	}); err != nil {
		t.Fatalf("send over starttls: %v", err)
	}

	// Refuse STARTTLS fallback when server does not advertise STARTTLS.
	srv.advertiseStartTLS = false
	if _, err := conn.ReadMail(context.Background(), "INBOX:10"); err == nil {
		t.Error("expected error when server omits STARTTLS")
	}

	// Refuse untrusted certificate without leaking credentials.
	srv.imapImplicitTLS = true
	srv.advertiseStartTLS = true
	settings["IMAP_SSL"] = "1"
	settings["IMAP_PORT"] = "993"
	encodedTLS, _ := json.Marshal(settings)
	_, wrongCAs := makeTestTLSConfig(t, "other.example.test")
	untrustedFactory := NewFactory(
		WithDialer(srv.dial),
		WithTLSConfig(func(host string) *tls.Config {
			return &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: wrongCAs}
		}),
		WithTimeout(3*time.Second),
	)
	untrustedConn, err := untrustedFactory(connectors.Environment{
		Secrets: contracttest.Secrets{Name: string(encodedTLS)},
		Clock:   contracttest.Clock{},
	})
	if err != nil {
		t.Fatalf("open untrusted: %v", err)
	}
	_, readErr := untrustedConn.ReadMail(context.Background(), "INBOX:10")
	var ce *core.ConnectorError
	if !errors.As(readErr, &ce) || ce.Exit() != core.ExitExternal {
		t.Fatalf("expected ConnectorError exit 4 for bad cert, got %v", readErr)
	}
	if strings.Contains(readErr.Error(), testIMAPPassword) {
		t.Error("certificate error leaked password")
	}
}

func TestCollectPaginationUIDValidityAndStaleRef(t *testing.T) {
	srv := seedFakeServer(t)
	srv.uidValidity["INBOX"] = "7"
	srv.mailboxes["INBOX"] = map[int][]byte{}
	for u := 1; u <= 6; u++ {
		srv.mailboxes["INBOX"][u] = buildTestMail(
			"claire@partner.example", "owner@company.example",
			fmt.Sprintf("Mail %d", u), "body",
			fmt.Sprintf("<u%d@partner.example>", u), "", "", "", nil,
		)
	}
	encoded, _ := json.Marshal(baseIMAPSettings("brouillon"))
	factory := NewFactory(WithDialer(srv.dial), WithTLSConfig(srv.tlsConfigFor), WithTimeout(3*time.Second))
	conn, err := factory(connectors.Environment{
		Secrets: contracttest.Secrets{Name: string(encoded)},
		Clock:   contracttest.Clock{},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Initial pass reads the top 3 newest UIDs (4, 5, 6).
	col1, err := conn.Collect(ctx, core.CollectRequest{MailLimit: 3})
	if err != nil {
		t.Fatalf("collect 1: %v", err)
	}
	if len(col1.Messages) != 3 || col1.Messages[0].Ref != "INBOX;UIDVALIDITY=7:4" {
		t.Fatalf("unexpected first pass: %+v", col1.Messages)
	}

	// Idempotent second pass reads 0 messages.
	col2, err := conn.Collect(ctx, core.CollectRequest{Cursors: col1.Cursors, MailLimit: 3})
	if err != nil || len(col2.Messages) != 0 {
		t.Fatalf("expected 0 messages on replay, got %d (%v)", len(col2.Messages), err)
	}

	// Server renumbers UIDVALIDITY -> ReadMail on old ref fails 404/stale, Collect warns.
	srv.uidValidity["INBOX"] = "8"
	_, staleErr := conn.ReadMail(ctx, "INBOX;UIDVALIDITY=7:4")
	var ce *core.ConnectorError
	if !errors.As(staleErr, &ce) || !ce.StaleReference || ce.Status != 404 {
		t.Fatalf("expected stale 404 error, got %+v", staleErr)
	}
	col3, err := conn.Collect(ctx, core.CollectRequest{Cursors: col2.Cursors, MailLimit: 3})
	if err != nil || len(col3.Warnings) == 0 {
		t.Fatalf("expected renumber warning, got err=%v warnings=%v", err, col3.Warnings)
	}

	// FindMail locates by internet Message-ID; malformed ref is blocked before dialing.
	finder := conn.(core.ConnectorMailFinder)
	refs, err := finder.FindMail(ctx, "<u6@partner.example>")
	if err != nil || len(refs) != 1 || refs[0] != "INBOX;UIDVALIDITY=8:6" {
		t.Fatalf("FindMail = %v, err = %v", refs, err)
	}
	beforeConns := srv.connCount()
	if _, err := conn.ReadMail(ctx, "INBOX:1\r\nLOGOUT"); err == nil || srv.connCount() != beforeConns {
		t.Fatal("non-digit UID must be rejected before dialing")
	}
}

func TestWriteFailuresBccIsolationAndGuardrails(t *testing.T) {
	srv := seedFakeServer(t)
	encoded, _ := json.Marshal(baseIMAPSettings("direct"))
	factory := NewFactory(WithDialer(srv.dial), WithTLSConfig(srv.tlsConfigFor), WithTimeout(3*time.Second))
	conn, err := factory(connectors.Environment{
		Secrets: contracttest.Secrets{Name: string(encoded)},
		Clock:   contracttest.Clock{},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// SendChat checks Permit first, then returns external error.
	chatWriter := conn.(core.ConnectorWrite)
	var failure core.Failure
	if _, err := chatWriter.SendChat(ctx, core.WriteAuthorization{}, core.ChatMessageWrite{ChatRef: "c-1"}); !errors.As(err, &failure) || failure.Exit() != core.ExitGuardrail {
		t.Fatalf("expected exit 3 on unauthorized SendChat, got %v", err)
	}
	chatAuth, _ := contracttest.Authorize(core.PreflightActionMessage, "c-1")
	if _, err := chatWriter.SendChat(ctx, chatAuth, core.ChatMessageWrite{ChatRef: "c-1"}); !errors.As(err, &failure) || failure.Exit() != core.ExitExternal {
		t.Fatalf("expected exit 4 on SendChat, got %v", err)
	}

	// Bcc in envelope & Sent APPEND, stripped from SMTP payload.
	writer := conn.(core.ConnectorMailWrite)
	createAuth, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	if _, err := writer.WriteMail(ctx, createAuth, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{"claire@partner.example"}, Bcc: []string{"secret-bcc@company.example"}},
		Subject:    "Bcc test",
		HTMLBody:   "<p>Body</p>",
	}); err != nil {
		t.Fatalf("send with bcc: %v", err)
	}
	srv.mu.Lock()
	lastSent := srv.sent[len(srv.sent)-1]
	lastAppend := srv.appends[len(srv.appends)-1]
	srv.mu.Unlock()
	if !strings.Contains(strings.Join(lastSent.rcpt, ","), "secret-bcc@company.example") {
		t.Errorf("Bcc missing from SMTP envelope: %v", lastSent.rcpt)
	}
	if bytes.Contains(lastSent.raw, []byte("secret-bcc@company.example")) {
		t.Error("Bcc leaked into delivered SMTP body")
	}
	if lastAppend.folder != "Sent" || !bytes.Contains(lastAppend.raw, []byte("Bcc: secret-bcc@company.example")) {
		t.Error("Bcc missing from Sent folder APPEND")
	}

	// Partial SMTP recipient refusal succeeds and surfaces refused addresses on MailReceipt.
	srv.mu.Lock()
	srv.rejectRcpts["bob@partner.example"] = true
	srv.mu.Unlock()
	partialReceipt, partialErr := writer.WriteMail(ctx, createAuth, core.MailWrite{
		Operation: core.MailCreate,
		Recipients: core.MailRecipients{
			To: []string{"claire@partner.example"},
			Cc: []string{"bob@partner.example"},
		},
		Subject:  "Partial refusal",
		HTMLBody: "<p>Hi</p>",
	})
	if partialErr != nil {
		t.Fatalf("partial refusal should succeed: %v", partialErr)
	}
	if !slices.Equal(partialReceipt.RefusedRecipients, []string{"bob@partner.example"}) {
		t.Fatalf("RefusedRecipients = %v, want [bob@partner.example]", partialReceipt.RefusedRecipients)
	}

	// Total SMTP recipient refusal is certain (WriteMayHaveLeft == false).
	srv.mu.Lock()
	srv.rejectRcpts["claire@partner.example"] = true
	srv.mu.Unlock()
	_, refuseErr := writer.WriteMail(ctx, createAuth, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{"claire@partner.example"}},
		Subject:    "Refused",
		HTMLBody:   "<p>x</p>",
	})
	if refuseErr == nil || core.WriteMayHaveLeft(refuseErr) {
		t.Fatalf("expected certain failure on total refusal, got %v", refuseErr)
	}

	// SMTP server without AUTH fails before MAIL FROM as a certain failure.
	srv.mu.Lock()
	delete(srv.rejectRcpts, "claire@partner.example")
	delete(srv.rejectRcpts, "bob@partner.example")
	srv.omitSMTPAuth = true
	sentBeforeNoAuth := len(srv.sent)
	srv.mu.Unlock()
	_, noAuthErr := writer.WriteMail(ctx, createAuth, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{"claire@partner.example"}},
		Subject:    "No AUTH",
		HTMLBody:   "<p>x</p>",
	})
	if noAuthErr == nil || core.WriteMayHaveLeft(noAuthErr) {
		t.Fatalf("expected certain failure when SMTP server lacks AUTH, got %v", noAuthErr)
	}
	srv.mu.Lock()
	sentAfterNoAuth := len(srv.sent)
	srv.omitSMTPAuth = false
	srv.mu.Unlock()
	if sentAfterNoAuth != sentBeforeNoAuth {
		t.Fatal("mail was sent without SMTP AUTH")
	}

	// Disconnect after DATA is uncertain (WriteMayHaveLeft == true).
	srv.mu.Lock()
	delete(srv.rejectRcpts, "claire@partner.example")
	srv.failAfterData = true
	srv.mu.Unlock()
	_, uncertainErr := writer.WriteMail(ctx, createAuth, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{"claire@partner.example"}},
		Subject:    "Cut after DATA",
		HTMLBody:   "<p>x</p>",
	})
	if !core.WriteMayHaveLeft(uncertainErr) {
		t.Fatalf("expected uncertain failure after DATA disconnect, got %v", uncertainErr)
	}

	// Forward checks original attachments strictly before sending.
	srv.mu.Lock()
	srv.failAfterData = false
	srv.mu.Unlock()
	fwdAuth, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailForward))
	if _, err := writer.WriteMail(ctx, fwdAuth, core.MailWrite{
		Operation:     core.MailForward,
		OriginalRef:   "INBOX:10",
		Recipients:    core.MailRecipients{To: []string{"bob@partner.example"}},
		OriginalFiles: nil,
	}); err == nil {
		t.Error("expected forward mismatch error when original attachment is omitted")
	}
	if _, err := writer.WriteMail(ctx, fwdAuth, core.MailWrite{
		Operation:     core.MailForward,
		OriginalRef:   "INBOX:10",
		Recipients:    core.MailRecipients{To: []string{"bob@partner.example"}},
		OriginalFiles: []core.SourceFile{{Name: "contract.pdf", Size: 16}},
	}); err != nil {
		t.Fatalf("forward with matching original files: %v", err)
	}

	// Dial failure never leaks credentials.
	srv.mu.Lock()
	srv.dialErr = errSimulatedDial
	srv.mu.Unlock()
	_, dialFail := conn.ReadMail(ctx, "INBOX:10")
	if dialFail == nil || strings.Contains(dialFail.Error(), testIMAPPassword) {
		t.Fatalf("unexpected dial error: %v", dialFail)
	}

	// Timeout on stalled server returns CodeExternal without leaking credentials.
	srv.mu.Lock()
	srv.dialErr = nil
	srv.hangConn = true
	srv.mu.Unlock()
	timeoutFactory := NewFactory(WithDialer(srv.dial), WithTLSConfig(srv.tlsConfigFor), WithTimeout(25*time.Millisecond))
	timeoutConn, err := timeoutFactory(connectors.Environment{
		Secrets: contracttest.Secrets{Name: string(encoded)},
		Clock:   contracttest.Clock{},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, timeoutErr := timeoutConn.ReadMail(ctx, "INBOX:10")
	var ce *core.ConnectorError
	if !errors.As(timeoutErr, &ce) || ce.Exit() != core.ExitExternal || strings.Contains(ce.Error(), testIMAPPassword) {
		t.Fatalf("expected timeout ConnectorError without secret, got %v", timeoutErr)
	}

	// Wrong IMAP password returns CodeAuthRequired (exit 7) without leaking the password.
	srv.mu.Lock()
	srv.hangConn = false
	srv.mu.Unlock()
	badSettings := baseIMAPSettings("direct")
	badSettings["IMAP_PASSWORD"] = "wrong-secret-password"
	badEncoded, _ := json.Marshal(badSettings)
	badConn, err := factory(connectors.Environment{
		Secrets: contracttest.Secrets{Name: string(badEncoded)},
		Clock:   contracttest.Clock{},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, authErr := badConn.ReadMail(ctx, "INBOX:10")
	if !errors.As(authErr, &ce) || ce.Exit() != core.ExitAuth || strings.Contains(ce.Error(), "wrong-secret-password") {
		t.Fatalf("expected auth error without secret, got %v", authErr)
	}
}
