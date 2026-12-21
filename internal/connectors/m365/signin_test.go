package m365

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const (
	deviceSecret = "synthetic-device-code"
	codeAnswer   = `{"device_code":"` + deviceSecret + `","user_code":"ABCD-1234",` +
		`"verification_uri":"https://microsoft.com/devicelogin","expires_in":900,"interval":5}`
	pendingAnswer = `{"error":"authorization_pending","error_codes":[70016]}`
	signedIn      = `{"access_token":"` + secondAccess + `","refresh_token":"` + secondRefresh + `","expires_in":3600,` +
		`"scope":"https://graph.microsoft.com/Mail.Read https://graph.microsoft.com/Calendars.ReadWrite"}`
)

// movingClock advances by each pause.
type movingClock struct{ now time.Time }

func (c *movingClock) Now() time.Time { return c.now }

// signing opens an account whose clock follows its pauses.
func signing(t *testing.T, token *core.ConnectorToken, answers ...reply) (*account, *microsoft) {
	t.Helper()
	provider, clock := &microsoft{answers: answers}, &movingClock{now: contracttest.Now}
	opened := openAccount(t, provider, token, application())
	opened.environment.Clock = clock
	opened.environment.Sleep = func(ctx context.Context, pause time.Duration) error {
		opened.pauses = append(opened.pauses, pause)
		clock.now = clock.now.Add(pause)
		return ctx.Err()
	}
	return opened, provider
}

func formOf(t *testing.T, request sent) url.Values {
	t.Helper()
	form, err := url.ParseQuery(request.body)
	if err != nil {
		t.Fatal(err)
	}
	return form
}

func TestSignInStoresTheTokenOnceTheOwnerAgreed(t *testing.T) {
	old := stored(-time.Hour)
	old.RefusedAt = "2026-01-14T08:00:00Z"
	opened, provider := signing(t, &old, answer(200, codeAnswer), answer(400, pendingAnswer),
		answer(400, `{"error":"slow_down"}`), answer(200, signedIn))
	lines := []string{}
	var signer core.ConnectorSignIn = opened
	rights, err := signer.SignIn(context.Background(), func(line string) { lines = append(lines, line) })
	if err != nil || !rights.Valid || !slices.Equal(rights.Scopes, []string{"Calendars.ReadWrite", "Mail.Read"}) {
		t.Fatalf("got %+v %v", rights, err)
	}
	shown := strings.Join(lines, "\n")
	if len(lines) != 3 || !strings.Contains(shown, deviceCodePage) || !strings.Contains(shown, "ABCD-1234") || !strings.Contains(shown, "15") {
		t.Errorf("shown %q", lines)
	}
	expectNoSecret(t, shown, rights)
	if strings.Contains(shown, deviceSecret) {
		t.Error("the device code is shown")
	}
	if want := []time.Duration{5 * time.Second, 5 * time.Second, 10 * time.Second}; !slices.Equal(opened.pauses, want) {
		t.Errorf("pauses %v", opened.pauses)
	}
	want := core.ConnectorToken{Access: secondAccess, Refresh: secondRefresh, ExpiresAt: contracttest.Now.Add(time.Hour + 20*time.Second),
		Scope: "https://graph.microsoft.com/Mail.Read https://graph.microsoft.com/Calendars.ReadWrite"}
	if opened.token(t) != want || opened.tokens.Writes() != 1 || opened.tokens.Held() {
		t.Error("the stored token is not the one given, or the lock is kept")
	}
	base := strings.TrimSuffix(tokenURL, "token")
	if len(provider.asked) != 4 || provider.asked[0].address != base+"devicecode" || provider.asked[1].address != tokenURL {
		t.Fatalf("asked %q", provider.methods())
	}
	first, next := formOf(t, provider.asked[0]), formOf(t, provider.asked[1])
	if first.Get("client_id") != testClient || first.Get("scope") != signInScopes {
		t.Errorf("the code is asked with %v", first)
	}
	if next.Get("grant_type") != deviceCodeGrant || next.Get("client_id") != testClient || next.Get("device_code") != deviceSecret {
		t.Error("the token is not asked with the device code")
	}
}

func TestSignInAsksForTheFixedScopesAndNoMore(t *testing.T) {
	asked := strings.Fields(signInScopes)
	if want := append(strings.Fields(defaultScopes), "Calendars.ReadWrite", "Mail.ReadWrite"); !slices.Equal(asked, want) {
		t.Errorf("got %q", asked)
	}
	if !slices.Contains(asked, "offline_access") {
		t.Error("without offline_access there is no refresh token")
	}
}

func TestAFailedSignInLeavesTheStoredTokenAlone(t *testing.T) {
	code := answer(200, codeAnswer)
	for name, c := range map[string]struct {
		answers []reply
		code    string
		told    string
	}{
		"an application that is refused": {[]reply{answer(400, `{"error":"invalid_client","error_codes":[7000218],`+
			`"error_description":"AADSTS7000218: The request must contain a secret for `+testTenant+`.\r\nTrace ID: x"}`)},
			core.CodeAuthRequired, "AADSTS7000218, invalid_client"},
		"an owner who refuses": {[]reply{code, answer(400, pendingAnswer), answer(400, `{"error":"authorization_declined",`+
			`"error_description":"AADSTS70000: The user denied the request."}`)}, core.CodeAuthRequired, "AADSTS70000, authorization_declined"},
		"an answer without a code":  {[]reply{answer(200, `{}`)}, core.CodeExternal, ""},
		"an answer without a token": {[]reply{code, answer(200, `{"token_type":"Bearer"}`)}, core.CodeAuthRequired, "without an access token"},
		"a code that ends": {[]reply{answer(200, strings.Replace(codeAnswer, "900", "12", 1)), answer(400, pendingAnswer),
			answer(400, pendingAnswer), answer(400, pendingAnswer)}, core.CodeAuthRequired, "timed out"},
		"a service that asks to wait long": {[]reply{answer(http.StatusTooManyRequests, `{}`, "Retry-After", "3600")}, core.CodeRateLimited, ""},
	} {
		t.Run(name, func(t *testing.T) {
			token := stored(time.Hour)
			opened, provider := signing(t, &token, c.answers...)
			_, err := opened.SignIn(context.Background(), func(string) {})
			if failure := failureOf(t, err); failure.Code != c.code || !strings.Contains(failure.Reason, c.told) ||
				strings.Contains(failure.Reason, deviceSecret) {
				t.Errorf("got %+v", failure)
			}
			if opened.token(t) != token || opened.tokens.Writes() != 0 {
				t.Error("the stored token changed")
			}
			if len(provider.asked) != len(c.answers) {
				t.Errorf("%d requests, not %d", len(provider.asked), len(c.answers))
			}
		})
	}
}

func TestASignInThatIsGivenUpStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	opened, provider := signing(t, nil, answer(200, codeAnswer))
	_, err := opened.SignIn(ctx, func(string) { cancel() })
	if _ = failureOf(t, err); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if len(provider.asked) != 1 || opened.tokens.Writes() != 0 {
		t.Errorf("%d requests, %d tokens stored", len(provider.asked), opened.tokens.Writes())
	}
}

func TestAnotherAccountMaySignIn(t *testing.T) {
	token := stored(time.Hour)
	opened, _ := signing(t, &token, answer(200, ownerAnswer), answer(200, codeAnswer), answer(200, signedIn),
		answer(200, strings.ReplaceAll(ownerAnswer, "owner-1", "owner-2")))
	if owner, err := opened.Owner(context.Background()); err != nil || owner.AccountID != "owner-1" {
		t.Fatalf("got %+v %v", owner, err)
	}
	if _, err := opened.SignIn(context.Background(), func(string) {}); err != nil {
		t.Fatal(err)
	}
	if owner, err := opened.Owner(context.Background()); err != nil || owner.AccountID != "owner-2" {
		t.Errorf("got %+v %v", owner, err)
	}
}
