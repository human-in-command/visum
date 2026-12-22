package gmail

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const testAuthCode = "synthetic-auth-code"

func extractShownAuthURL(t *testing.T, lines []string) *url.URL {
	t.Helper()
	for _, line := range lines {
		if strings.HasPrefix(line, authURL+"?") {
			parsed, err := url.Parse(line)
			if err != nil {
				t.Fatalf("parse auth URL: %v", err)
			}
			return parsed
		}
	}
	t.Fatalf("authorization URL not shown in %v", lines)
	return nil
}

func TestSignInLoopbackPKCEStoresTokenAndClearsOwner(t *testing.T) {
	old := stored(time.Hour)
	old.RefusedAt = "2026-01-14T08:00:00Z"
	scopeLine := strings.Join(defaultScopes, " ")
	tokenJSON := fmt.Sprintf(
		`{"access_token":%q,"refresh_token":%q,"expires_in":3600,"scope":%q}`,
		secondAccess, secondRefresh, scopeLine,
	)
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"emailAddress":"first@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusOK, tokenJSON),
		answer(http.StatusOK, `{"emailAddress":"second@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
	}}
	acc := openAccount(t, google, &old, application())
	acc.environment.Sleep = func(ctx context.Context, _ time.Duration) error {
		<-ctx.Done()
		return ctx.Err()
	}

	// Prime cached owner before re-signing in.
	owner1, err := acc.Owner(context.Background())
	if err != nil || owner1.Mail != "first@example.test" {
		t.Fatalf("initial Owner: %+v, %v", owner1, err)
	}

	callbackDone := make(chan error, 1)
	lines := []string{}
	authURLReady := make(chan *url.URL, 1)
	var shownCount int

	rights, err := acc.SignIn(context.Background(), func(line string) {
		lines = append(lines, line)
		shownCount++
		if strings.HasPrefix(line, authURL+"?") {
			parsed, parseErr := url.Parse(line)
			if parseErr == nil {
				authURLReady <- parsed
			}
			go func() {
				u := <-authURLReady
				redirect := u.Query().Get("redirect_uri")
				state := u.Query().Get("state")
				client := &http.Client{Timeout: 2 * time.Second}

				// Request without state must return 404.
				req404, reqErr := http.NewRequestWithContext(context.Background(), http.MethodGet, redirect, nil)
				if reqErr != nil {
					callbackDone <- reqErr
					return
				}
				resp404, reqErr := client.Do(req404)
				if reqErr != nil {
					callbackDone <- reqErr
					return
				}
				_ = resp404.Body.Close()
				if resp404.StatusCode != http.StatusNotFound {
					callbackDone <- fmt.Errorf("expected 404 without state, got %d", resp404.StatusCode)
					return
				}

				// Callback with code and matching state returns 200.
				cbURL := redirect + "?code=" + url.QueryEscape(testAuthCode) + "&state=" + url.QueryEscape(state)
				req200, reqErr := http.NewRequestWithContext(context.Background(), http.MethodGet, cbURL, nil)
				if reqErr != nil {
					callbackDone <- reqErr
					return
				}
				resp200, reqErr := client.Do(req200)
				if reqErr != nil {
					callbackDone <- reqErr
					return
				}
				body, _ := io.ReadAll(resp200.Body)
				_ = resp200.Body.Close()
				if resp200.StatusCode != http.StatusOK || len(body) == 0 {
					callbackDone <- fmt.Errorf("unexpected callback response %d %q", resp200.StatusCode, string(body))
					return
				}
				callbackDone <- nil
			}()
		}
	})
	if err != nil {
		t.Fatalf("SignIn failed: %v", err)
	}
	if cbErr := <-callbackDone; cbErr != nil {
		t.Fatalf("loopback callback check failed: %v", cbErr)
	}
	if !rights.Valid || len(rights.Scopes) != len(defaultScopes) {
		t.Fatalf("unexpected rights: %+v", rights)
	}
	if shownCount != 3 {
		t.Fatalf("expected 3 shown lines, got %d (%v)", shownCount, lines)
	}

	parsedAuth := extractShownAuthURL(t, lines)
	q := parsedAuth.Query()
	if q.Get("client_id") != testClientID || q.Get("response_type") != "code" ||
		q.Get("access_type") != "offline" || q.Get("prompt") != "consent" ||
		q.Get("code_challenge_method") != "S256" || q.Get("scope") != scopeLine {
		t.Fatalf("unexpected auth URL query: %v", q)
	}

	// Verify PKCE S256 challenge matches code_verifier sent to token endpoint.
	tokenReq := google.asked[2]
	form, _ := url.ParseQuery(tokenReq.body)
	if form.Get("grant_type") != "authorization_code" || form.Get("code") != testAuthCode ||
		form.Get("client_id") != testClientID || form.Get("client_secret") != testSecret ||
		form.Get("redirect_uri") != q.Get("redirect_uri") {
		t.Fatalf("unexpected token exchange form: %v", form)
	}
	sum := sha256.Sum256([]byte(form.Get("code_verifier")))
	if gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:]); gotChallenge != q.Get("code_challenge") {
		t.Fatalf("PKCE challenge mismatch: got %q, want %q", gotChallenge, q.Get("code_challenge"))
	}

	// Verify stored token updated, RefusedAt cleared, lock released, and cached owner invalidated.
	saved, found, _ := acc.tokens.ReadToken(context.Background(), Name)
	if !found || saved.Access != secondAccess || saved.Refresh != secondRefresh || saved.RefusedAt != "" ||
		acc.tokens.Writes() != 1 || acc.tokens.Held() {
		t.Fatalf("unexpected stored token state: found=%t saved=%+v writes=%d held=%t",
			found, saved, acc.tokens.Writes(), acc.tokens.Held())
	}
	owner2, err := acc.Owner(context.Background())
	if err != nil || owner2.Mail != "second@example.test" {
		t.Fatalf("expected refreshed owner after SignIn, got %+v, %v", owner2, err)
	}
	shownText := strings.Join(lines, "\n")
	for _, secret := range []string{testSecret, secondAccess, secondRefresh, testAuthCode} {
		if strings.Contains(shownText, secret) {
			t.Errorf("secret %q leaked into shown lines", secret)
		}
	}
}

func TestSignInPastedCallbackURL(t *testing.T) {
	scopeLine := strings.Join(defaultScopes, " ")
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, fmt.Sprintf(`{"access_token":%q,"refresh_token":%q,"expires_in":3600,"scope":%q}`,
			secondAccess, secondRefresh, scopeLine)),
	}}
	acc := openAccount(t, google, nil, application())
	acc.environment.Sleep = func(ctx context.Context, _ time.Duration) error {
		<-ctx.Done()
		return ctx.Err()
	}
	pasted := make(chan string, 1)
	rights, err := acc.signInWithPaste(context.Background(), func(line string) {
		if strings.HasPrefix(line, authURL+"?") {
			u, _ := url.Parse(line)
			pasted <- "http://127.0.0.1:9999/?code=" + testAuthCode + "&state=" + u.Query().Get("state")
		}
	}, pasted)
	if err != nil || !rights.Valid {
		t.Fatalf("pasted callback SignIn failed: %+v, %v", rights, err)
	}
}

func TestSignInFailuresLeaveStoredTokenUntouched(t *testing.T) {
	initial := stored(time.Hour)

	t.Run("missing client settings", func(t *testing.T) {
		acc := openAccount(t, &fakeGoogle{}, &initial, map[string]string{})
		_, err := acc.SignIn(context.Background(), func(string) {})
		if failureOf(t, err).Code != core.CodeAuthRequired || acc.tokens.Writes() != 0 {
			t.Fatalf("expected CodeAuthRequired and 0 writes, got %v", err)
		}
	})

	t.Run("google error on callback", func(t *testing.T) {
		acc := openAccount(t, &fakeGoogle{}, &initial, application())
		acc.environment.Sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
		pasted := make(chan string, 1)
		_, err := acc.signInWithPaste(context.Background(), func(line string) {
			if strings.HasPrefix(line, authURL+"?") {
				pasted <- "http://127.0.0.1:9999/?error=access_denied&state=ignored"
			}
		}, pasted)
		if failureOf(t, err).Code != core.CodeAuthRequired || acc.tokens.Writes() != 0 {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("state mismatch", func(t *testing.T) {
		acc := openAccount(t, &fakeGoogle{}, &initial, application())
		acc.environment.Sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
		pasted := make(chan string, 1)
		_, err := acc.signInWithPaste(context.Background(), func(line string) {
			if strings.HasPrefix(line, authURL+"?") {
				pasted <- "http://127.0.0.1:9999/?code=" + testAuthCode + "&state=wrong-state"
			}
		}, pasted)
		if failureOf(t, err).Code != core.CodeAuthRequired || acc.tokens.Writes() != 0 {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("missing scopes refused", func(t *testing.T) {
		google := &fakeGoogle{answers: []reply{
			answer(http.StatusOK, fmt.Sprintf(`{"access_token":%q,"refresh_token":%q,"expires_in":3600,"scope":"https://www.googleapis.com/auth/gmail.readonly"}`,
				secondAccess, secondRefresh)),
		}}
		acc := openAccount(t, google, &initial, application())
		acc.environment.Sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
		pasted := make(chan string, 1)
		_, err := acc.signInWithPaste(context.Background(), func(line string) {
			if strings.HasPrefix(line, authURL+"?") {
				u, _ := url.Parse(line)
				pasted <- "http://127.0.0.1:9999/?code=" + testAuthCode + "&state=" + u.Query().Get("state")
			}
		}, pasted)
		fail := failureOf(t, err)
		if fail.Code != core.CodeAuthRequired || !strings.Contains(fail.Reason, "gmail.compose") || acc.tokens.Writes() != 0 {
			t.Fatalf("got %+v", fail)
		}
	})

	t.Run("oauth token exchange error hides secret", func(t *testing.T) {
		google := &fakeGoogle{answers: []reply{
			answer(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"Malformed code"}`),
		}}
		acc := openAccount(t, google, &initial, application())
		acc.environment.Sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
		pasted := make(chan string, 1)
		_, err := acc.signInWithPaste(context.Background(), func(line string) {
			if strings.HasPrefix(line, authURL+"?") {
				u, _ := url.Parse(line)
				pasted <- "http://127.0.0.1:9999/?code=" + testAuthCode + "&state=" + u.Query().Get("state")
			}
		}, pasted)
		fail := failureOf(t, err)
		if fail.Code != core.CodeAuthRequired || fail.RemoteCode != "invalid_grant" ||
			strings.Contains(fail.Reason, testSecret) || acc.tokens.Writes() != 0 {
			t.Fatalf("got %+v", fail)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		acc := openAccount(t, &fakeGoogle{}, &initial, application())
		acc.environment.Sleep = func(context.Context, time.Duration) error { return nil }
		_, err := acc.SignIn(context.Background(), func(string) {})
		if failureOf(t, err).Code != core.CodeAuthRequired || acc.tokens.Writes() != 0 {
			t.Fatalf("expected timeout refusal, got %v", err)
		}
	})

	t.Run("context canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		acc := openAccount(t, &fakeGoogle{}, &initial, application())
		acc.environment.Sleep = func(waitCtx context.Context, _ time.Duration) error {
			<-waitCtx.Done()
			return waitCtx.Err()
		}
		_, err := acc.SignIn(ctx, func(string) { cancel() })
		if !errors.Is(err, context.Canceled) || acc.tokens.Writes() != 0 {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})

	saved, _, _ := openAccount(t, &fakeGoogle{}, &initial, application()).tokens.ReadToken(context.Background(), Name)
	if !slices.Equal(strings.Fields(saved.Scope), defaultScopes) {
		t.Fatalf("unexpected initial token helper check")
	}
}

// The exported paste hook runs the same flow as the internal one, so `visum connection` can offer
// the pasted callback address without the package internals.
func TestSignInWithPasteHookRunsTheFlow(t *testing.T) {
	scopeLine := strings.Join(defaultScopes, " ")
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, fmt.Sprintf(`{"access_token":%q,"refresh_token":%q,"expires_in":3600,"scope":%q}`,
			secondAccess, secondRefresh, scopeLine)),
	}}
	acc := openAccount(t, google, nil, application())
	acc.environment.Sleep = func(ctx context.Context, _ time.Duration) error {
		<-ctx.Done()
		return ctx.Err()
	}
	pasted := make(chan string, 1)
	rights, err := acc.SignInWithPaste(context.Background(), func(line string) {
		if strings.HasPrefix(line, authURL+"?") {
			u, _ := url.Parse(line)
			pasted <- "http://127.0.0.1:9999/?code=" + testAuthCode + "&state=" + u.Query().Get("state")
		}
	}, pasted)
	if err != nil || !rights.Valid {
		t.Fatalf("SignInWithPaste failed: %+v, %v", rights, err)
	}
}
