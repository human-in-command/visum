package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const (
	testAPIURL = "https://chat.example.test/api"
	testToken  = "xoxp-synthetic-slack-user-token"
)

type fakeAnswer struct {
	status int
	body   string
}

func okAnswer(body string) fakeAnswer {
	return fakeAnswer{status: http.StatusOK, body: body}
}

type fakeSlack struct {
	routes   map[string]fakeAnswer
	sequence map[string][]fakeAnswer
	calls    []string
	queries  map[string][]url.Values
	lastBody []byte
	serve    func(method string, query url.Values) (fakeAnswer, bool)
}

func (f *fakeSlack) RoundTrip(req *http.Request) (*http.Response, error) {
	method := path.Base(req.URL.Path)
	f.calls = append(f.calls, method)
	query := req.URL.Query()
	if f.queries == nil {
		f.queries = map[string][]url.Values{}
	}
	f.queries[method] = append(f.queries[method], query)
	if req.Body != nil {
		f.lastBody, _ = io.ReadAll(req.Body)
	}
	answer := f.answer(method, query)
	if answer.status == 0 {
		answer.status = http.StatusOK
	}
	return &http.Response{
		StatusCode: answer.status,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(answer.body)),
	}, nil
}

func (f *fakeSlack) answer(method string, query url.Values) fakeAnswer {
	if f.serve != nil {
		if answer, ok := f.serve(method, query); ok {
			return answer
		}
	}
	if queued := f.sequence[method]; len(queued) > 0 {
		f.sequence[method] = queued[1:]
		return queued[0]
	}
	candidates := []string{
		method + "?channel=" + query.Get("channel"),
		method + "?user=" + query.Get("user"),
		method,
	}
	for _, key := range candidates {
		if answer, ok := f.routes[key]; ok {
			return answer
		}
	}
	return fakeAnswer{status: http.StatusNotFound, body: `{"ok":false,"error":"unrouted"}`}
}

func (f *fakeSlack) callCount(method string) int {
	count := 0
	for _, call := range f.calls {
		if call == method {
			count++
		}
	}
	return count
}

func openTestConnector(
	t testing.TB,
	settingsMap map[string]string,
	transport http.RoundTripper,
) (*Connector, error) {
	t.Helper()
	encoded, err := json.Marshal(settingsMap)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	if transport == nil {
		transport = contracttest.NewTape()
	}
	conn, err := Open(connectors.Environment{
		Config:    contracttest.NoConfig{},
		Secrets:   contracttest.Secrets{Name: string(encoded)},
		Clock:     contracttest.Clock{},
		Transport: transport,
		Sleep:     func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	if err != nil {
		return nil, err
	}
	return conn.(*Connector), nil
}

func openWithFake(t testing.TB, envoi string, fake *fakeSlack) (*Connector, error) {
	t.Helper()
	settingsMap := map[string]string{settingToken: testToken, settingURL: testAPIURL}
	if envoi != "" {
		settingsMap[settingSendMode] = envoi
	}
	return openTestConnector(t, settingsMap, fake)
}

func connectorError(t *testing.T, err error) *core.ConnectorError {
	t.Helper()
	var ce *core.ConnectorError
	if !errors.As(err, &ce) {
		t.Fatalf("expected a ConnectorError, got %v", err)
	}
	return ce
}

func TestSettingsMissingToken(t *testing.T) {
	_, err := openTestConnector(t, map[string]string{settingURL: testAPIURL}, nil)
	ce := connectorError(t, err)
	if ce.Code != core.CodeAuthRequired || !strings.Contains(ce.Reason, settingToken) {
		t.Fatalf("expected auth_required naming %s, got %+v", settingToken, ce)
	}
	if strings.Contains(ce.Reason, testToken) {
		t.Fatal("reason must not carry a secret")
	}
}

func TestSettingsDefaultURL(t *testing.T) {
	c, err := openTestConnector(t, map[string]string{settingToken: testToken}, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if c.settings.baseURL != DefaultAPIURL {
		t.Fatalf("base URL = %q, want %q", c.settings.baseURL, DefaultAPIURL)
	}
}

func TestSettingsURLAccepted(t *testing.T) {
	accepted := []string{
		"https://chat.example.test/api",
		"https://chat.example.test/api/",
		"http://localhost:8080/api",
		"http://127.0.0.1/api",
		"http://[::1]/api",
		"http://100.64.0.1/api",
		"http://relay.example.ts.net/api",
	}
	for _, raw := range accepted {
		c, err := openTestConnector(t, map[string]string{settingToken: testToken, settingURL: raw}, nil)
		if err != nil {
			t.Fatalf("%s: expected acceptance, got %v", raw, err)
		}
		if strings.HasSuffix(c.settings.baseURL, "/") {
			t.Fatalf("%s: base URL keeps a trailing slash: %q", raw, c.settings.baseURL)
		}
	}
}

func TestSettingsURLRefused(t *testing.T) {
	refused := []string{
		"http://chat.example.test/api",
		"https://chat.example.test/api?token=x",
		"https://chat.example.test/api#fragment",
		"https://user:secret@chat.example.test/api",
		"not a url",
	}
	for _, raw := range refused {
		_, err := openTestConnector(t, map[string]string{settingToken: testToken, settingURL: raw}, nil)
		ce := connectorError(t, err)
		if ce.Code != core.CodeAuthRequired {
			t.Fatalf("%s: expected auth_required, got %+v", raw, ce)
		}
		if strings.Contains(ce.Reason, "secret") || strings.Contains(ce.Reason, testToken) {
			t.Fatalf("%s: reason leaks a credential: %q", raw, ce.Reason)
		}
	}
}

func TestSendModeIsClosedByDefaultAndCaseInsensitive(t *testing.T) {
	cases := map[string]bool{"": false, "brouillon": false, "DIRECT": true, " direct ": true}
	for mode, wantSend := range cases {
		c, err := openWithFake(t, mode, &fakeSlack{})
		if err != nil {
			t.Fatalf("mode %q: open: %v", mode, err)
		}
		draft, err := c.DraftOnly(context.Background())
		if err != nil {
			t.Fatalf("mode %q: DraftOnly: %v", mode, err)
		}
		if draft == wantSend {
			t.Fatalf("mode %q: DraftOnly = %v, want send=%v", mode, draft, wantSend)
		}
	}
}

func TestRightsAreOfflineAndScoped(t *testing.T) {
	ctx := context.Background()
	fake := &fakeSlack{}
	read, err := openWithFake(t, "", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	rights, err := read.Rights(ctx)
	if err != nil || !rights.Valid || len(rights.Scopes) != 1 || rights.Scopes[0] != "slack:read" {
		t.Fatalf("read-only rights = %+v, err %v", rights, err)
	}
	write, err := openWithFake(t, "direct", fake)
	if err != nil {
		t.Fatalf("open direct: %v", err)
	}
	rights, err = write.Rights(ctx)
	if err != nil || len(rights.Scopes) != 2 || rights.Scopes[1] != "slack:write" {
		t.Fatalf("direct rights = %+v, err %v", rights, err)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("Rights must make no call, got %v", fake.calls)
	}
}

func TestRightsWithoutTokenIsInvalid(t *testing.T) {
	c := &Connector{env: connectors.Environment{
		Config:     contracttest.NoConfig{},
		Secrets:    contracttest.Secrets{Name: `{}`},
		Clock:      contracttest.Clock{},
		Transport:  &fakeSlack{},
		Translator: nil,
	}}
	rights, err := c.Rights(context.Background())
	if err != nil {
		t.Fatalf("Rights: %v", err)
	}
	if rights.Valid || rights.Problem == "" {
		t.Fatalf("expected invalid rights with a problem, got %+v", rights)
	}
}

func TestCredentialsAreRedacted(t *testing.T) {
	c, err := openWithFake(t, "direct", &fakeSlack{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	printed := fmt.Sprintf("%v|%+v|%#v|%s", c, c, c.settings, c.settings)
	encoded, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal connector: %v", err)
	}
	settingsJSON, err := json.Marshal(c.settings)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	for name, text := range map[string]string{"printed": printed, "json": string(encoded), "settings": string(settingsJSON)} {
		if strings.Contains(text, testToken) || strings.Contains(text, "xoxp-") {
			t.Fatalf("%s output leaks the token: %s", name, text)
		}
	}
}

func TestCapabilitiesDeclareTheChatSource(t *testing.T) {
	caps := (&Connector{}).Capabilities()
	if caps.Source != Name || caps.Label != Label || caps.RefPrefix != RefPrefix || caps.MaxTextRunes != MaxTextRunes {
		t.Fatalf("identity mismatch: %+v", caps)
	}
	if !caps.CanRead || !caps.CanWrite || !caps.CanSend || !caps.SupportsPreflight || !caps.Chats ||
		!caps.MentionsOwner || !caps.RoutesByChannel || !caps.PlainTextOnly {
		t.Fatalf("missing chat capabilities: %+v", caps)
	}
	if caps.SupportsAttachments || caps.SocialNetwork || caps.Drafts || caps.BlindCopy || len(caps.Marks) != 0 {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
}

func TestOutOfScopeReadsAreRefused(t *testing.T) {
	ctx := context.Background()
	fake := &fakeSlack{}
	c, err := openWithFake(t, "", fake)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := c.ReadMail(ctx, "sl:C_1:1768464000.000100"); err == nil {
		t.Fatal("ReadMail must be refused")
	}
	if _, err := c.ListAttachments(ctx, "sl:C_1:1768464000.000100"); err == nil {
		t.Fatal("ListAttachments must be refused")
	}
	if _, err := c.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "sl:C_1:1768464000.000100", FileID: "F1"}); err == nil {
		t.Fatal("ReadAttachment must be refused")
	}
	if len(fake.calls) != 0 {
		t.Fatalf("refused reads must make no call, got %v", fake.calls)
	}
}
