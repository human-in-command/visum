package m365

import (
	"context"
	"embed"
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

//go:embed testdata
var recorded embed.FS

const (
	firstAccess   = "synthetic-access-first"
	firstRefresh  = "synthetic-refresh-first"
	secondAccess  = "synthetic-access-second"
	secondRefresh = "synthetic-refresh-second"
	testTenant    = "synthetic-tenant-id"
	testClient    = "synthetic-client-id"
	tokenURL      = "https://login.microsoftonline.com/" + testTenant + "/oauth2/v2.0/token"
)

// stored is the token of the tests, whose access ends after life.
func stored(life time.Duration) core.ConnectorToken {
	return core.ConnectorToken{Access: firstAccess, Refresh: firstRefresh, Scope: "Mail.Read User.Read",
		ExpiresAt: contracttest.Now.Add(life)}
}

// sent is a request as the double of Microsoft received it.
type sent struct {
	method, address, query, credential, prefer, body string
}

// microsoft answers each request in turn, and keeps what it received.
type microsoft struct {
	answers []reply
	asked   []sent
}

// reply is one answer of Microsoft, or the error of a call that got none.
type reply struct {
	status int
	body   string
	header http.Header
	err    error
}

func (m *microsoft) RoundTrip(request *http.Request) (*http.Response, error) {
	received := sent{method: request.Method, address: request.URL.String(), query: request.URL.RawQuery,
		prefer: request.Header.Get("Prefer"), credential: request.Header.Get("Authorization")}
	if request.Body != nil {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		received.body = string(body)
	}
	m.asked = append(m.asked, received)
	if len(m.asked) > len(m.answers) {
		return nil, errors.New("this request is not expected")
	}
	given := m.answers[len(m.asked)-1]
	if given.err != nil {
		return nil, given.err
	}
	return &http.Response{StatusCode: given.status, Header: given.header, Body: io.NopCloser(strings.NewReader(given.body)),
		Request: request}, nil
}

func answer(status int, body string, header ...string) reply {
	given := http.Header{}
	for i := 0; i+1 < len(header); i += 2 {
		given.Set(header[i], header[i+1])
	}
	return reply{status: status, body: body, header: given}
}

// account is a connector under test, with what it was given.
type account struct {
	*Connector
	tokens *contracttest.Tokens
	pauses []time.Duration
}

// openAccount opens a connector on a transport; a nil token is a connection that was never made.
func openAccount(t *testing.T, transport http.RoundTripper, token *core.ConnectorToken, settings map[string]string) *account {
	t.Helper()
	encoded, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	opened := &account{tokens: &contracttest.Tokens{}}
	if token != nil {
		opened.tokens = contracttest.NewTokens(Name, *token)
	}
	connector, err := Open(connectors.Environment{Config: utcConfig{}, Secrets: contracttest.Secrets{Name: string(encoded)},
		Tokens: opened.tokens, Clock: contracttest.Clock{}, Transport: transport, Translator: tr,
		Sleep: func(_ context.Context, pause time.Duration) error {
			opened.pauses = append(opened.pauses, pause)
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	opened.Connector = connector.(*Connector)
	return opened
}

// utcConfig sets the zone of the owner, so that no test depends on the one of the machine.
type utcConfig struct{ contracttest.NoConfig }

func (utcConfig) Value(section, key string) (string, bool) {
	if section == "general" && key == "fuseau" {
		return "UTC", true
	}
	return "", false
}

func application() map[string]string {
	return map[string]string{settingTenant: testTenant, settingClient: testClient}
}

func (a *account) token(t *testing.T) core.ConnectorToken {
	t.Helper()
	token, found, err := a.tokens.ReadToken(context.Background(), Name)
	if err != nil || !found {
		t.Fatalf("no token is stored: found=%t err=%v", found, err)
	}
	return token
}

// failureOf is the connector failure of err, which must show none of the secrets of the tests, nor the organization.
func failureOf(t *testing.T, err error) *core.ConnectorError {
	t.Helper()
	var failure *core.ConnectorError
	if !errors.As(err, &failure) {
		t.Fatalf("got %v, not a connector failure", err)
	}
	expectNoSecret(t, err)
	return failure
}

func expectNoSecret(t *testing.T, values ...any) {
	t.Helper()
	for _, value := range values {
		shown := fmt.Sprintf("%v %+v %#v", value, value, value)
		if encoded, err := json.Marshal(value); err == nil {
			shown += string(encoded)
		}
		for _, secret := range []string{firstAccess, firstRefresh, secondAccess, secondRefresh, testTenant, testClient, "Bearer"} {
			if strings.Contains(shown, secret) {
				t.Errorf("a %T shows a secret", value)
			}
		}
	}
}

func TestOpenMakesNoCallAndDeclaresWhatItDoes(t *testing.T) {
	provider := &microsoft{}
	opened := openAccount(t, provider, nil, nil)
	declared := opened.Capabilities()
	if declared.Source != "m365" || declared.Label != "Graph" || !declared.CanRead || !declared.Chats || !declared.MentionsOwner ||
		!declared.CanWrite || !declared.CanSend || !declared.BlindCopy || !declared.Drafts {
		t.Errorf("got %+v", declared)
	}
	if draft, err := opened.DraftOnly(context.Background()); draft || err != nil {
		t.Errorf("draft only: %t %v", draft, err)
	}
	if len(provider.asked) != 0 {
		t.Errorf("opening the connector makes %d calls", len(provider.asked))
	}
}

func TestNothingPrintsWhatTheConnectorHolds(t *testing.T) {
	token := stored(time.Hour)
	opened := openAccount(t, &microsoft{}, &token, application())
	expectNoSecret(t, opened.Connector, opened.Connector.tokens)
	loaded, err := loadSettings(opened.environment)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(loaded)
	if err != nil {
		t.Fatal(err)
	}
	shown := fmt.Sprintf("%v %+v %#v %s %s", loaded, loaded, loaded, loaded.String(), encoded)
	if strings.Contains(shown, testTenant) || strings.Contains(shown, testClient) {
		t.Errorf("the settings show: %s", shown)
	}
}

func TestRightsAreToldFromTheStoredToken(t *testing.T) {
	ended, refused, empty := stored(-time.Hour), stored(time.Hour), stored(time.Hour)
	ended.Refresh, refused.RefusedAt, empty.Access = "", "2026-01-14T08:00:00Z", ""
	valid, renewable := stored(time.Hour), stored(-time.Hour)
	for name, c := range map[string]struct {
		token   *core.ConnectorToken
		problem string // "" for a valid connection
	}{
		"a valid token":                    {&valid, ""},
		"an expired token that is renewed": {&renewable, ""},
		"an expired token without refresh": {&ended, "no refresh token"},
		"an empty token":                   {&empty, "empty token"},
		"a token refused for good":         {&refused, "refused by the provider since 2026-01-14T08:00+00:00"},
		"no token":                         {nil, "not connected"},
	} {
		provider := &microsoft{}
		rights, err := openAccount(t, provider, c.token, nil).Rights(context.Background())
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if rights.Valid != (c.problem == "") || !strings.Contains(rights.Problem, c.problem) || (rights.Problem == "") != rights.Valid {
			t.Errorf("%s: valid=%t problem=%q", name, rights.Valid, rights.Problem)
		}
		if c.token != nil && !slices.Equal(rights.Scopes, []string{"Mail.Read", "User.Read"}) {
			t.Errorf("%s: scopes %v", name, rights.Scopes)
		}
		if c.token != nil && rights.ExpiresAt != core.ToUTCISO(c.token.ExpiresAt) {
			t.Errorf("%s: expires %s", name, rights.ExpiresAt)
		}
		if len(provider.asked) != 0 {
			t.Errorf("%s: the rights make a call", name)
		}
		expectNoSecret(t, rights)
	}
}

func TestOwnerIsReadOnce(t *testing.T) {
	token := stored(time.Hour)
	tape := contracttest.NewTape(contracttest.LoadExchanges(t, recorded, "testdata/owner.json")...)
	opened := openAccount(t, tape, &token, nil)
	for range 2 {
		owner, err := opened.Owner(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if owner.Name != "Camille Demo" || owner.Mail != "camille.demo@example.com" ||
			owner.AccountID != "owner-account-1" ||
			!slices.Equal(owner.Addresses, []string{"camille.demo@example.com", "camille@tenant.example.com"}) {
			t.Errorf("got %+v", owner)
		}
		owner.Addresses[0] = "changed@example.com" // a caller changes its own copy
	}
	if problems := tape.Problems(); len(problems) != 0 {
		t.Error(problems)
	}
}

func TestOwnerWithoutAnIdentityIsAFailure(t *testing.T) {
	token := stored(time.Hour)
	for _, body := range []string{`{}`, `{"mail":"camille@example.com"}`, ``, `<html>`} {
		provider := &microsoft{answers: []reply{answer(http.StatusOK, body)}}
		owner, err := openAccount(t, provider, &token, nil).Owner(context.Background())
		if err == nil {
			t.Errorf("%q gives an owner: %+v", body, owner)
			continue
		}
		if failure := failureOf(t, err); failure.Code != core.CodeExternal {
			t.Errorf("%q: code %s", body, failure.Code)
		}
	}
}

func TestRenewalAsksMicrosoftAndStoresItsAnswer(t *testing.T) {
	worn := stored(time.Minute)
	provider := &microsoft{answers: []reply{
		answer(http.StatusOK, `{"access_token":"`+secondAccess+`","expires_in":3599,"token_type":"Bearer"}`),
		answer(http.StatusOK, `{"id":"owner-1"}`),
	}}
	opened := openAccount(t, provider, &worn, application())
	if _, err := opened.Owner(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(provider.asked) != 2 {
		t.Fatalf("%d requests", len(provider.asked))
	}
	renewal := provider.asked[0]
	form, err := url.ParseQuery(renewal.body)
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{"grant_type": {"refresh_token"}, "client_id": {testClient}, "refresh_token": {firstRefresh},
		"scope": {"Mail.Read User.Read"}}
	if renewal.method != http.MethodPost || renewal.address != tokenURL || form.Encode() != want.Encode() || renewal.credential != "" {
		t.Errorf("the renewal is %s %s, with a credential: %t", renewal.method, renewal.address, renewal.credential != "")
	}
	if provider.asked[1].credential != "Bearer "+secondAccess {
		t.Error("the read does not leave with the new token")
	}
	// What Microsoft does not give again is kept.
	next := opened.token(t)
	if next.Access != secondAccess || next.Refresh != firstRefresh || next.Scope != worn.Scope ||
		!next.ExpiresAt.Equal(contracttest.Now.Add(3599*time.Second)) {
		t.Error("the stored token is not the one Microsoft gave")
	}
}

func TestRenewalAnswerLifetimes(t *testing.T) {
	for text, want := range map[string]time.Duration{`3599`: 3599 * time.Second, `"600"`: 600 * time.Second,
		`null`: time.Hour, `"soon"`: time.Hour, `-5`: time.Hour, `1e18`: time.Hour} {
		var given tokenAnswer
		if err := json.Unmarshal([]byte(`{"refresh_token":"`+secondRefresh+`","scope":"Chat.Read","expires_in":`+text+`}`), &given); err != nil {
			t.Fatal(err)
		}
		token := given.token(stored(0), contracttest.Now)
		if got := token.ExpiresAt.Sub(contracttest.Now); got != want || token.Refresh != secondRefresh || token.Scope != "Chat.Read" {
			t.Errorf("%s: it lives %s, want %s", text, got, want)
		}
	}
}

func TestRenewalThatFails(t *testing.T) {
	refused := `{"error":"invalid_grant","error_codes":[700082],"error_description":"AADSTS700082: the refresh token ` +
		firstRefresh + ` has expired.\r\nTrace ID: 1"}`
	for name, c := range map[string]struct {
		answers  []reply
		code     string
		reason   string
		recorded bool
	}{
		"refused for good": {[]reply{answer(http.StatusBadRequest, refused)},
			core.CodeAuthRequired, "AADSTS700082, invalid_grant", true},
		"refused for another cause": {[]reply{answer(http.StatusUnauthorized, `{"error":"invalid_client"}`)},
			core.CodeAuthRequired, "invalid_client", false},
		"refused without a word": {[]reply{answer(http.StatusForbidden, `<html>`)},
			core.CodeAuthRequired, "HTTP 403", false},
		"throttled": {[]reply{answer(http.StatusTooManyRequests, ``, "Retry-After", "3600")},
			core.CodeRateLimited, "https://login.microsoftonline.com", false},
		"down": {[]reply{answer(http.StatusServiceUnavailable, ``), answer(http.StatusServiceUnavailable, ``),
			answer(http.StatusServiceUnavailable, ``)}, core.CodeExternal, "https://login.microsoftonline.com", false},
		"out of reach": {[]reply{{err: errors.New("no route to " + tokenURL)}},
			core.CodeExternal, "https://login.microsoftonline.com", false},
		"redirected": {[]reply{answer(http.StatusFound, ``, "Location", tokenURL)},
			core.CodeExternal, "https://login.microsoftonline.com", false},
		"an answer that is not JSON": {[]reply{answer(http.StatusOK, `<html>`)},
			core.CodeExternal, "https://login.microsoftonline.com", false},
		"an answer without a token": {[]reply{answer(http.StatusOK, `{"token_type":"Bearer"}`)},
			core.CodeExternal, "https://login.microsoftonline.com", false},
	} {
		worn := stored(-time.Hour)
		provider := &microsoft{answers: c.answers}
		opened := openAccount(t, provider, &worn, application())
		_, err := opened.Owner(context.Background())
		failure := failureOf(t, err)
		if failure.Code != c.code || !strings.Contains(failure.Reason, c.reason) {
			t.Errorf("%s: %s, %q", name, failure.Code, failure.Reason)
		}
		if strings.Contains(failure.Reason, "expired") || strings.Contains(failure.Reason, "Trace") {
			t.Errorf("%s: the sentence of Microsoft is quoted: %q", name, failure.Reason)
		}
		if got := opened.token(t); (got.RefusedAt != "") != c.recorded || got.Refresh != firstRefresh {
			t.Errorf("%s: recorded=%t", name, got.RefusedAt != "")
		}
		if len(provider.asked) != len(c.answers) {
			t.Errorf("%s: %d requests, want %d", name, len(provider.asked), len(c.answers))
		}
	}
}

func TestRenewalNeedsTheApplicationAndARefreshToken(t *testing.T) {
	worn, ended := stored(-time.Hour), stored(-time.Hour)
	ended.Refresh = ""
	for name, c := range map[string]struct {
		token    core.ConnectorToken
		settings map[string]string
		reason   string
	}{
		"no settings":      {worn, nil, "app settings missing"},
		"no client id":     {worn, map[string]string{settingTenant: testTenant}, settingClient + " missing"},
		"a blank tenant":   {worn, map[string]string{settingTenant: " ", settingClient: testClient}, settingTenant + " missing"},
		"no refresh token": {ended, application(), "no refresh token"},
	} {
		provider := &microsoft{}
		_, err := openAccount(t, provider, &c.token, c.settings).Owner(context.Background())
		if failure := failureOf(t, err); failure.Code != core.CodeAuthRequired || !strings.Contains(failure.Reason, c.reason) {
			t.Errorf("%s: %s, %q", name, failure.Code, failure.Reason)
		}
		if len(provider.asked) != 0 {
			t.Errorf("%s: %d requests", name, len(provider.asked))
		}
	}
}
