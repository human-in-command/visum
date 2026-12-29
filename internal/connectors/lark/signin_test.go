package lark

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const testAuthCode = "synthetic-lark-auth-code"

func TestSignInWithPasteFallbackAndPKCE(t *testing.T) {
	old := storedToken(time.Hour)
	old.RefusedAt = "2026-01-14T08:00:00Z"
	wantScopes := requestedScopes(true)
	scopeLine := strings.Join(wantScopes, " ")

	var tokenPayload map[string]string
	callNum := 0
	transport := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		callNum++
		switch {
		case req.URL.Path == userInfoPath && callNum == 1:
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0, "data": map[string]any{"name": "First Owner", "open_id": "ou_first"},
			}), nil
		case req.URL.Path == oauthTokenPath:
			body, _ := io.ReadAll(req.Body)
			_ = json.Unmarshal(body, &tokenPayload)
			return jsonResponse(http.StatusOK, map[string]any{
				"code":          0,
				"access_token":  testNextAccess,
				"refresh_token": testNextRefresh,
				"expires_in":    7200,
				"scope":         scopeLine,
			}), nil
		case req.URL.Path == userInfoPath:
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0, "data": map[string]any{"name": "Second Owner", "open_id": "ou_second"},
			}), nil
		default:
			return nil, errors.New("unexpected request: " + req.URL.String())
		}
	})

	c, tokens := openTestConnector(t, baseSettings(), &old, transport)
	c.environment.Sleep = func(ctx context.Context, _ time.Duration) error {
		<-ctx.Done()
		return ctx.Err()
	}
	c.listen = func(string, string) (net.Listener, error) {
		return nil, errors.New("address already in use")
	}

	owner1, err := c.Owner(context.Background())
	if err != nil || owner1.Name != "First Owner" {
		t.Fatalf("initial Owner: %+v %v", owner1, err)
	}

	pasted := make(chan string, 1)
	lines := []string{}
	var authParsed *url.URL
	rights, err := c.SignInWithPaste(context.Background(), func(line string) {
		lines = append(lines, line)
		if strings.HasPrefix(line, larkAuthBase+authorizePath+"?") {
			u, parseErr := url.Parse(line)
			if parseErr == nil {
				authParsed = u
				pasted <- defaultRedirectURI + "?code=" + testAuthCode + "&state=" + u.Query().Get("state")
			}
		}
	}, pasted)
	if err != nil {
		t.Fatalf("SignInWithPaste failed: %v", err)
	}
	if !rights.Valid || len(rights.Scopes) != len(wantScopes) {
		t.Fatalf("unexpected rights: %+v", rights)
	}
	if authParsed == nil {
		t.Fatalf("authorization URL not shown in %v", lines)
	}

	q := authParsed.Query()
	if q.Get("client_id") != testClientID || q.Get("redirect_uri") != defaultRedirectURI ||
		q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		q.Get("scope") != scopeLine {
		t.Fatalf("unexpected auth URL query: %v", q)
	}
	if tokenPayload["grant_type"] != "authorization_code" || tokenPayload["code"] != testAuthCode ||
		tokenPayload["client_id"] != testClientID || tokenPayload["client_secret"] != testClientSecret ||
		tokenPayload["redirect_uri"] != defaultRedirectURI {
		t.Fatalf("unexpected token exchange body: %v", tokenPayload)
	}
	sum := sha256.Sum256([]byte(tokenPayload["code_verifier"]))
	if gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:]); gotChallenge != q.Get("code_challenge") {
		t.Fatalf("PKCE challenge mismatch: got %q want %q", gotChallenge, q.Get("code_challenge"))
	}

	saved, found, _ := tokens.ReadToken(context.Background(), Name)
	if !found || saved.Access != testNextAccess || saved.Refresh != testNextRefresh || saved.RefusedAt != "" {
		t.Fatalf("unexpected stored token: found=%t saved=%+v", found, saved)
	}
	owner2, err := c.Owner(context.Background())
	if err != nil || owner2.Name != "Second Owner" {
		t.Fatalf("expected refreshed owner after SignIn, got %+v %v", owner2, err)
	}
	shownText := strings.Join(lines, "\n")
	if !strings.Contains(shownText, "Local callback port unavailable") {
		t.Fatalf("expected paste fallback notice in %q", shownText)
	}
	for _, secret := range []string{testClientSecret, testNextAccess, testNextRefresh, testAuthCode} {
		if strings.Contains(shownText, secret) {
			t.Errorf("secret %q leaked into shown output", secret)
		}
	}
}

func TestCallbackHandlerAndReadOnlyScopes(t *testing.T) {
	readOnlySettings := map[string]string{
		settingClientID:     testClientID,
		settingClientSecret: testClientSecret,
	}
	c, _ := openTestConnector(t, readOnlySettings, nil, nil)
	if slices.Contains(c.scopes(), "im:message.send_as_user") {
		t.Fatalf("read-only connector requested send scopes: %v", c.scopes())
	}

	received := make(chan string, 1)
	h := callbackHandler("/callback", nil, received)

	rec404 := httptest.NewRecorder()
	h.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/wrong?state=abc", nil))
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on wrong path, got %d", rec404.Code)
	}

	recNoState := httptest.NewRecorder()
	h.ServeHTTP(recNoState, httptest.NewRequest(http.MethodGet, "/callback?code=123", nil))
	if recNoState.Code != http.StatusNotFound {
		t.Fatalf("expected 404 without state, got %d", recNoState.Code)
	}

	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, "/callback?code=xyz&state=abc", nil))
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid callback, got %d", recOK.Code)
	}
	if got := <-received; got != "/callback?code=xyz&state=abc" {
		t.Fatalf("unexpected received callback URI: %q", got)
	}
}

func TestSignInFailuresAndTokenRefreshRetry(t *testing.T) {
	initial := storedToken(time.Hour)

	t.Run("listen failure without paste channel", func(t *testing.T) {
		c, tokens := openTestConnector(t, baseSettings(), &initial, nil)
		c.listen = func(string, string) (net.Listener, error) { return nil, errors.New("busy") }
		_, err := c.SignIn(context.Background(), func(string) {})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeExternal || tokens.Writes() != 0 {
			t.Fatalf("expected CodeExternal and 0 writes, got %v", err)
		}
	})

	t.Run("state mismatch and missing scopes", func(t *testing.T) {
		c, tokens := openTestConnector(t, baseSettings(), &initial, nil)
		c.listen = func(string, string) (net.Listener, error) { return nil, errors.New("busy") }
		c.environment.Sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
		pasted := make(chan string, 1)
		_, err := c.SignInWithPaste(context.Background(), func(line string) {
			if strings.HasPrefix(line, larkAuthBase+authorizePath+"?") {
				pasted <- defaultRedirectURI + "?code=" + testAuthCode + "&state=wrong"
			}
		}, pasted)
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired || tokens.Writes() != 0 {
			t.Fatalf("expected state mismatch CodeAuthRequired, got %v", err)
		}

		cScope, tokScope := openTestConnector(t, baseSettings(), &initial, stubRoundTripper(func(*http.Request) (*http.Response, error) {
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0, "access_token": testNextAccess, "refresh_token": testNextRefresh,
				"expires_in": 3600, "scope": "offline_access im:chat:readonly",
			}), nil
		}))
		cScope.listen = func(string, string) (net.Listener, error) { return nil, errors.New("busy") }
		cScope.environment.Sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
		pasted2 := make(chan string, 1)
		_, err = cScope.SignInWithPaste(context.Background(), func(line string) {
			if strings.HasPrefix(line, larkAuthBase+authorizePath+"?") {
				u, _ := url.Parse(line)
				pasted2 <- defaultRedirectURI + "?code=" + testAuthCode + "&state=" + u.Query().Get("state")
			}
		}, pasted2)
		if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired || !strings.Contains(ce.Reason, "im:resource") || tokScope.Writes() != 0 {
			t.Fatalf("expected missing scope refusal, got %v", err)
		}
	})

	t.Run("timeout via env.Wait and context cancel", func(t *testing.T) {
		c, tokens := openTestConnector(t, baseSettings(), &initial, nil)
		c.listen = func(string, string) (net.Listener, error) { return nil, errors.New("busy") }
		c.environment.Sleep = func(context.Context, time.Duration) error { return nil }
		pasted := make(chan string)
		_, err := c.SignInWithPaste(context.Background(), func(string) {}, pasted)
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired || tokens.Writes() != 0 {
			t.Fatalf("expected timeout CodeAuthRequired, got %v", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		c2, _ := openTestConnector(t, baseSettings(), &initial, nil)
		c2.listen = func(string, string) (net.Listener, error) { return nil, errors.New("busy") }
		c2.environment.Sleep = func(wctx context.Context, _ time.Duration) error { <-wctx.Done(); return wctx.Err() }
		_, err = c2.SignInWithPaste(ctx, func(string) { cancel() }, make(chan string))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})

	t.Run("read refreshes once on Lark expired token code 99991677", func(t *testing.T) {
		attempts := 0
		refreshes := 0
		transport := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == oauthTokenPath {
				refreshes++
				return jsonResponse(http.StatusOK, map[string]any{
					"code": 0, "access_token": testNextAccess, "refresh_token": testNextRefresh, "expires_in": 3600,
				}), nil
			}
			attempts++
			if attempts == 1 {
				return jsonResponse(http.StatusOK, map[string]any{"code": 99991677, "msg": "token expired"}), nil
			}
			if req.Header.Get("Authorization") != "Bearer "+testNextAccess {
				t.Errorf("expected refreshed bearer token on retry")
			}
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0, "data": map[string]any{"name": "Camille", "open_id": "ou_1"},
			}), nil
		})
		c, _ := openTestConnector(t, baseSettings(), &initial, transport)
		owner, err := c.Owner(context.Background())
		if err != nil || owner.Name != "Camille" || attempts != 2 || refreshes != 1 {
			t.Fatalf("expected single refresh retry: owner=%+v err=%v attempts=%d refreshes=%d",
				owner, err, attempts, refreshes)
		}
	})

	t.Run("read refreshes once on HTTP 400 with Lark code 99991663", func(t *testing.T) {
		attempts := 0
		refreshes := 0
		transport := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == oauthTokenPath {
				refreshes++
				return jsonResponse(http.StatusOK, map[string]any{
					"code": 0, "access_token": testNextAccess, "refresh_token": testNextRefresh, "expires_in": 3600,
				}), nil
			}
			attempts++
			if attempts == 1 {
				return jsonResponse(http.StatusBadRequest, map[string]any{"code": 99991663, "msg": "invalid access token"}), nil
			}
			if req.Header.Get("Authorization") != "Bearer "+testNextAccess {
				t.Errorf("expected refreshed bearer token on retry")
			}
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0, "data": map[string]any{"name": "Camille", "open_id": "ou_1"},
			}), nil
		})
		c, _ := openTestConnector(t, baseSettings(), &initial, transport)
		owner, err := c.Owner(context.Background())
		if err != nil || owner.Name != "Camille" || attempts != 2 || refreshes != 1 {
			t.Fatalf("expected single refresh retry on HTTP 400 + 99991663: owner=%+v err=%v attempts=%d refreshes=%d",
				owner, err, attempts, refreshes)
		}
	})
}
