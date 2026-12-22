package gmail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const (
	firstAccess   = "synthetic-access-first"
	firstRefresh  = "synthetic-refresh-first"
	secondAccess  = "synthetic-access-second"
	secondRefresh = "synthetic-refresh-second"
	testClientID  = "synthetic-client-id"
	testSecret    = "synthetic-client-secret"
)

type utcConfig struct{}

func (utcConfig) Value(section, key string) (string, bool) {
	if section == "general" && key == "fuseau" {
		return "UTC", true
	}
	return "", false
}
func (utcConfig) Bool(_, _ string) (bool, bool)    { return false, false }
func (utcConfig) Int(_, _ string) (int, bool)      { return 0, false }
func (utcConfig) Section(string) map[string]string { return map[string]string{} }

func application() map[string]string {
	return map[string]string{settingClientID: testClientID, settingClientSecret: testSecret}
}

func stored(life time.Duration) core.ConnectorToken {
	return core.ConnectorToken{
		Access:    firstAccess,
		Refresh:   firstRefresh,
		Scope:     strings.Join(defaultScopes, " "),
		ExpiresAt: contracttest.Now.Add(life),
	}
}

type recordedReq struct {
	method, address, query, credential, body string
}

type fakeGoogle struct {
	answers []reply
	asked   []recordedReq
}

type reply struct {
	status int
	body   string
	header http.Header
	err    error
}

func (f *fakeGoogle) RoundTrip(request *http.Request) (*http.Response, error) {
	rec := recordedReq{
		method:     request.Method,
		address:    request.URL.String(),
		query:      request.URL.RawQuery,
		credential: request.Header.Get("Authorization"),
	}
	if request.Body != nil {
		raw, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		rec.body = string(raw)
	}
	f.asked = append(f.asked, rec)
	if len(f.asked) > len(f.answers) {
		return nil, errors.New("unexpected request")
	}
	ans := f.answers[len(f.asked)-1]
	if ans.err != nil {
		return nil, ans.err
	}
	return &http.Response{
		StatusCode: ans.status,
		Header:     ans.header,
		Body:       io.NopCloser(strings.NewReader(ans.body)),
		Request:    request,
	}, nil
}

func answer(status int, body string, header ...string) reply {
	h := http.Header{}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	return reply{status: status, body: body, header: h}
}

type testAccount struct {
	*Connector
	tokens *contracttest.Tokens
	pauses []time.Duration
}

func openAccount(t *testing.T, transport http.RoundTripper, token *core.ConnectorToken, cfg map[string]string) *testAccount {
	t.Helper()
	encoded, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	acc := &testAccount{tokens: &contracttest.Tokens{}}
	if token != nil {
		acc.tokens = contracttest.NewTokens(Name, *token)
	}
	raw, err := Open(connectors.Environment{
		Config:     utcConfig{},
		Secrets:    contracttest.Secrets{Name: string(encoded)},
		Tokens:     acc.tokens,
		Clock:      contracttest.Clock{},
		Transport:  transport,
		Translator: tr,
		Sleep: func(_ context.Context, pause time.Duration) error {
			acc.pauses = append(acc.pauses, pause)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	acc.Connector = raw.(*Connector)
	return acc
}

func failureOf(t *testing.T, err error) *core.ConnectorError {
	t.Helper()
	var failure *core.ConnectorError
	if !errors.As(err, &failure) {
		t.Fatalf("expected *core.ConnectorError, got %T (%v)", err, err)
	}
	return failure
}

func b64url(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func TestRegisterDeclarationAndRedaction(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	reg := connectors.NewRegistry()
	if err := Register(reg, tr); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	tok := stored(time.Hour)
	conn, err := reg.Open(Name, connectors.Environment{
		Config:     utcConfig{},
		Secrets:    contracttest.Secrets{Name: fmt.Sprintf(`{"CLIENT_ID":%q,"CLIENT_SECRET":%q}`, testClientID, testSecret)},
		Tokens:     contracttest.NewTokens(Name, tok),
		Clock:      contracttest.Clock{},
		Transport:  &fakeGoogle{},
		Translator: tr,
	})
	if err != nil {
		t.Fatalf("Registry.Open failed: %v", err)
	}
	if gaps := connectors.DeclarationGaps(Name, conn); len(gaps) > 0 {
		t.Fatalf("DeclarationGaps: %v", gaps)
	}
	s, _ := loadSettings(connectors.Environment{Secrets: contracttest.Secrets{
		Name: fmt.Sprintf(`{"CLIENT_ID":%q,"CLIENT_SECRET":%q,"ENVOI":"direct"}`, testClientID, testSecret),
	}, Translator: tr})
	rendered := fmt.Sprintf("%s %v %+v %#v %s %#v", conn, conn, conn, conn, s, s)
	for _, secret := range []string{testClientID, testSecret, firstAccess, firstRefresh} {
		if strings.Contains(rendered, secret) {
			t.Errorf("secret %q leaked in %q", secret, rendered)
		}
	}
}

func TestDraftOnlyAndUnsupportedChats(t *testing.T) {
	ctx := context.Background()
	for _, cases := range []struct {
		cfg  map[string]string
		want bool
	}{
		{nil, true},
		{map[string]string{}, true},
		{map[string]string{"ENVOI": "brouillon"}, true},
		{map[string]string{"ENVOI": "yes"}, true},
		{map[string]string{"ENVOI": "direct"}, false},
		{map[string]string{"ENVOI": " DIRECT "}, false},
	} {
		acc := openAccount(t, &fakeGoogle{}, nil, cases.cfg)
		got, err := acc.DraftOnly(ctx)
		if err != nil || got != cases.want {
			t.Errorf("cfg %v: got (%v, %v), want (%v, nil)", cases.cfg, got, err, cases.want)
		}
	}
	acc := openAccount(t, &fakeGoogle{}, nil, nil)
	if _, err := acc.ReadChat(ctx, core.ChatQuery{Ref: "c1"}); failureOf(t, err).Code != core.CodeExternal {
		t.Fatalf("ReadChat should fail with CodeExternal")
	}
	if _, err := acc.ChatMembers(ctx, "c1"); failureOf(t, err).Code != core.CodeExternal {
		t.Fatalf("ChatMembers should fail with CodeExternal")
	}
}

func TestTokenRenewal401AndFinalRefusal(t *testing.T) {
	ctx := context.Background()
	// Expired token refreshes before calling /profile; refresh token preserved when omitted.
	tok := stored(-time.Minute)
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, fmt.Sprintf(`{"access_token":%q,"expires_in":1800}`, secondAccess)),
		answer(http.StatusOK, `{"emailAddress":"camille.demo@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
	}}
	acc := openAccount(t, google, &tok, application())
	owner, err := acc.Owner(ctx)
	if err != nil || owner.Mail != "camille.demo@example.test" {
		t.Fatalf("Owner: %+v, %v", owner, err)
	}
	form, _ := url.ParseQuery(google.asked[0].body)
	if form.Get("grant_type") != "refresh_token" || form.Get("client_secret") != testSecret ||
		form.Get("refresh_token") != firstRefresh {
		t.Errorf("unexpected token request body: %v", form)
	}
	saved, _, _ := acc.tokens.ReadToken(ctx, Name)
	if saved.Access != secondAccess || saved.Refresh != firstRefresh {
		t.Errorf("saved token mismatch")
	}

	// 401 on API call triggers one renewal and succeeds, retracting the 401 from stats.
	validTok := stored(time.Hour)
	google = &fakeGoogle{answers: []reply{
		answer(http.StatusUnauthorized, `{"error":{"status":"UNAUTHENTICATED"}}`),
		answer(http.StatusOK, fmt.Sprintf(`{"access_token":%q,"refresh_token":%q,"expires_in":3600}`, secondAccess, secondRefresh)),
		answer(http.StatusOK, `{"emailAddress":"camille.demo@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
	}}
	acc = openAccount(t, google, &validTok, application())
	if _, err := acc.Owner(ctx); err != nil {
		t.Fatalf("Owner after 401: %v", err)
	}
	if calls, _ := acc.Statistics().Get("appels"); calls.Int != 2 {
		t.Errorf("expected 2 counted calls (profile, sendAs) after 401 retraction, got %+v", calls)
	}

	// Final OAuth refusal marks token refused and hides secrets.
	google = &fakeGoogle{answers: []reply{
		answer(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"Token revoked\nsecond line"}`),
	}}
	acc = openAccount(t, google, &tok, application())
	_, err = acc.Owner(ctx)
	fail := failureOf(t, err)
	if fail.Code != core.CodeAuthRequired || fail.RemoteCode != "invalid_grant" {
		t.Errorf("got %+v", fail)
	}
	if strings.Contains(fail.Reason, testSecret) || strings.Contains(fail.Reason, firstRefresh) {
		t.Errorf("reason leaked secret: %s", fail.Reason)
	}
	rights, err := acc.Rights(ctx)
	if err != nil || rights.Valid || rights.Problem == "" {
		t.Errorf("expected invalid rights after refusal, got %+v, %v", rights, err)
	}
}

func TestRateLimit403NormalizedAndStatistics(t *testing.T) {
	ctx := context.Background()
	tok := stored(time.Hour)
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusForbidden, `{"error":{"errors":[{"reason":"rateLimitExceeded"}]}}`, "Retry-After", "2"),
		answer(http.StatusOK, `{"emailAddress":"camille.demo@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
	}}
	acc := openAccount(t, google, &tok, application())
	if _, err := acc.Owner(ctx); err != nil {
		t.Fatalf("Owner after 403 rate limit retry: %v", err)
	}
	if len(acc.pauses) != 1 || acc.pauses[0] != 2*time.Second {
		t.Errorf("expected 2s pause, got %v", acc.pauses)
	}
	stats := acc.Statistics()
	if v, _ := stats.Get("http_429"); v.Int != 1 {
		t.Errorf("expected http_429=1, got %+v", v)
	}
	if v, _ := stats.Get("retry_after_max_s"); v.Float != 2 {
		t.Errorf("expected retry_after_max_s=2, got %+v", v)
	}
	acc.ResetStatistics()
	if v, _ := acc.Statistics().Get("appels"); v.Int != 0 {
		t.Errorf("expected 0 calls after reset, got %+v", v)
	}
}

func TestReadMailParsingICalAndStaleRefs(t *testing.T) {
	ctx := context.Background()
	tok := stored(time.Hour)
	ics := "BEGIN:VCALENDAR\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nBEGIN:VALARM\r\nUID:alarm-ignored\r\nEND:VALARM\r\nUID:ev-uid-1\r\nEND:VEVENT\r\nEND:VCALENDAR"
	msgJSON, _ := json.Marshal(gmailMessage{
		ID:           "m1",
		ThreadID:     "t1",
		LabelIDs:     []string{"INBOX", "CATEGORY_PROMOTIONS"},
		InternalDate: "1768377662000",
		Payload: &gmailPart{
			MimeType: "multipart/mixed",
			Headers: []gmailHeader{
				{Name: "From", Value: "=?UTF-8?Q?Alex_Sample?= <alex@example.test>"},
				{Name: "To", Value: "camille@example.test"},
				{Name: "Subject", Value: "=?UTF-8?Q?Devis_=C3=A9t=C3=A9?="},
				{Name: "Message-ID", Value: "<m1@example.test>"},
			},
			Parts: []gmailPart{
				{
					PartID:   "0",
					MimeType: "text/html",
					Headers:  []gmailHeader{{Name: "Content-Type", Value: `text/html; charset="iso-8859-1"`}},
					Body:     &gmailBody{AttachmentID: "part-html", Size: 64},
				},
				{
					PartID:   "1",
					MimeType: "image/png",
					Filename: "pic.png",
					Headers:  []gmailHeader{{Name: "Content-ID", Value: "<img1>"}},
					Body:     &gmailBody{Size: 3, Data: b64url("png")},
				},
				{
					PartID:   "2",
					MimeType: "text/calendar",
					Body:     &gmailBody{Size: int64(len(ics)), Data: b64url(ics)},
				},
			},
		},
	})
	htmlBytes := []byte("<style>body{color:red}</style><p>Caf\xe9 <img src=\"cid:img1\"></p><p><img alt=\"logo\" src=\"https://x\"></p>")
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, string(msgJSON)),
		answer(http.StatusOK, `{"emailAddress":"camille@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusOK, fmt.Sprintf(`{"data":%q}`, base64.RawURLEncoding.EncodeToString(htmlBytes))),
	}}
	acc := openAccount(t, google, &tok, application())
	msg, err := acc.ReadMail(ctx, "m1")
	if err != nil {
		t.Fatalf("ReadMail: %v", err)
	}
	if msg.Subject != "Devis été" || msg.SourceClass != core.SourceClassOther ||
		msg.ICalUID != "ev-uid-1" || msg.MeetingType != "request" ||
		msg.Body != "Café [image 1]\n\nlogo" || len(msg.Images) != 1 || len(msg.Attachments) != 0 {
		t.Errorf("parsed mail mismatch: %+v", msg)
	}

	// Stale 404 and path-traversal refs.
	google = &fakeGoogle{answers: []reply{answer(http.StatusNotFound, `{"error":{"status":"NOT_FOUND"}}`)}}
	acc = openAccount(t, google, &tok, application())
	if !failureOf(t, func() error { _, err := acc.ReadMail(ctx, "gone"); return err }()).StaleReference {
		t.Error("expected StaleReference on 404")
	}
	google = &fakeGoogle{}
	acc = openAccount(t, google, &tok, application())
	if !failureOf(t, func() error { _, err := acc.ReadMail(ctx, "../etc"); return err }()).StaleReference || len(google.asked) != 0 {
		t.Error("expected immediate StaleReference without network call on traversal ref")
	}
}

func TestCollectPaginationDiscardedAndPartialErrors(t *testing.T) {
	ctx := context.Background()
	tok := stored(time.Hour)
	tok.Scope = "https://www.googleapis.com/auth/gmail.readonly"

	// CollectNotes and CollectChats do nothing and touch no network.
	google := &fakeGoogle{}
	acc := openAccount(t, google, &tok, application())
	for _, scope := range []core.CollectScope{core.CollectNotes, core.CollectChats} {
		col, err := acc.Collect(ctx, core.CollectRequest{Scope: scope})
		if err != nil || len(col.Messages) != 0 || col.FirstPass || len(google.asked) != 0 {
			t.Errorf("scope %q: got (%+v, %v), asked %d", scope, col, err, len(google.asked))
		}
	}

	// Subsequent pass paginates down to known ID, skips DRAFT/SPAM/404, warns on 500, and updates mails_vus.
	msgJSON := func(id, ts string, labels ...string) string {
		b, _ := json.Marshal(gmailMessage{
			ID:           id,
			ThreadID:     "t-" + id,
			LabelIDs:     labels,
			InternalDate: ts,
			Payload: &gmailPart{
				PartID:   "0",
				MimeType: "text/plain",
				Headers:  []gmailHeader{{Name: "From", Value: "alex@example.test"}, {Name: "Subject", Value: "S-" + id}},
				Body:     &gmailBody{Size: 5, Data: b64url("hello")},
			},
		})
		return string(b)
	}
	google = &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"emailAddress":"camille@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusOK, `{"messages":[{"id":"m4"},{"id":"m3"}],"nextPageToken":"p2"}`),
		answer(http.StatusOK, `{"messages":[{"id":"m2"},{"id":"m1"}]}`),
		answer(http.StatusOK, msgJSON("m4", "1768377720000", "INBOX")),
		answer(http.StatusOK, msgJSON("m3", "1768377690000", "SPAM")),
		answer(http.StatusNotFound, `{"error":{"status":"NOT_FOUND"}}`),
	}}
	acc = openAccount(t, google, &tok, application())
	col, err := acc.Collect(ctx, core.CollectRequest{
		Cursors:   core.ConnectorCursors{cursorSeen: json.RawMessage(`["m1"]`)},
		MailLimit: 2,
	})
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if col.FirstPass || len(col.Messages) != 1 || col.Messages[0].Ref != "m4" {
		t.Errorf("unexpected collection: %+v", col)
	}
	seen, _ := cursor[[]string](col.Cursors, cursorSeen)
	if !slices.Equal(seen, []string{"m4", "m1"}) {
		t.Errorf("expected seen [m4 m1] (SPAM and 404 kept unseen), got %v", seen)
	}
}

func TestReadAttachmentLimitsAndFindMailValidation(t *testing.T) {
	ctx := context.Background()
	tok := stored(time.Hour)
	acc := openAccount(t, &fakeGoogle{}, &tok, application())
	if _, err := acc.FindMail(ctx, " <bad id> "); err == nil {
		t.Error("expected FindMail to reject whitespace in message id")
	}

	msgJSON, _ := json.Marshal(gmailMessage{
		ID:       "m1",
		ThreadID: "t1",
		Payload: &gmailPart{
			MimeType: "multipart/mixed",
			Parts: []gmailPart{
				{PartID: "1", MimeType: "application/pdf", Filename: "../secret.pdf", Body: &gmailBody{Size: 10, Data: b64url("0123456789")}},
			},
		},
	})
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, string(msgJSON)),
		answer(http.StatusOK, string(msgJSON)),
	}}
	acc = openAccount(t, google, &tok, application())
	if _, err := acc.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "m1", FileID: "1", MaxBytes: 5}); err == nil {
		t.Error("expected attachment size limit error")
	}
	got, err := acc.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "m1", FileID: "1"})
	if err != nil || got.Name != "secret.pdf" || string(got.Content) != "0123456789" {
		t.Errorf("unexpected attachment: %+v, %v", got, err)
	}
}
