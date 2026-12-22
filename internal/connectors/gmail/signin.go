// OAuth 2.0 Desktop Loopback + PKCE (S256) sign-in for Gmail (ported from `assistant/connecteurs/gmail/connexion.py`).
// Binds an ephemeral loopback HTTP listener on 127.0.0.1:0, displays the authorization URL with S256 challenge and
// state, verifies the returned state, exchanges the authorization code for tokens, validates required scopes, and stores
// the resulting token via TokenKeeper.Store without ever logging or displaying secrets.

package gmail

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	authURL       = "https://accounts.google.com/o/oauth2/v2/auth"
	signInTimeout = 600 * time.Second
)

// SignIn runs the Google OAuth 2.0 loopback PKCE flow and stores the resulting token once all scopes are granted.
func (c *Connector) SignIn(ctx context.Context, show func(line string)) (core.ConnectorRights, error) {
	return c.signInWithPaste(ctx, show, nil)
}

// SignInWithPaste is SignIn accepting the callback address pasted on a channel (the browser may not
// sit on the machine of this process); the channel closes when nothing more will be pasted.
func (c *Connector) SignInWithPaste(
	ctx context.Context,
	show func(line string),
	pasted <-chan string,
) (core.ConnectorRights, error) {
	return c.signInWithPaste(ctx, show, pasted)
}

func (c *Connector) signInWithPaste(
	ctx context.Context,
	show func(line string),
	pasted <-chan string,
) (core.ConnectorRights, error) {
	app, err := loadSettings(c.environment)
	if err != nil {
		return core.ConnectorRights{}, err
	}
	state, err := randomURLToken(24)
	if err != nil {
		return core.ConnectorRights{}, err
	}
	verifier, err := randomURLToken(64)
	if err != nil {
		return core.ConnectorRights{}, err
	}
	callbackURL, redirectURI, err := c.awaitLoopbackCallback(ctx, app.clientID, state, verifier, show, pasted)
	if err != nil {
		return core.ConnectorRights{}, err
	}
	token, err := c.exchangeAuthCode(ctx, app, callbackURL, redirectURI, state, verifier)
	if err != nil {
		return core.ConnectorRights{}, err
	}
	if err := c.tokens.Store(ctx, token); err != nil {
		return core.ConnectorRights{}, err
	}
	c.forgetOwner()
	return c.Rights(ctx)
}

func (c *Connector) awaitLoopbackCallback(
	ctx context.Context,
	clientID, state, verifier string,
	show func(line string),
	pasted <-chan string,
) (callbackURL, redirectURI string, err error) {
	tr := c.environment.Translator
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "local OAuth callback listener could not start",
		}
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return "", "", &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "local OAuth callback listener address is unavailable",
		}
	}
	redirectURI = fmt.Sprintf("http://127.0.0.1:%d/", tcpAddr.Port)
	received := make(chan string, 1)
	srv := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.Contains(r.URL.RawQuery, "state=") {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, tr.T("msg.gmail_connexion.browser_done"))
			select {
			case received <- r.URL.RequestURI():
			default:
			}
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		_ = ln.Close()
	}()

	if show != nil {
		show(tr.T("msg.gmail_connexion.open_url"))
		show(authorizationURL(clientID, redirectURI, state, verifier, c.scopes()))
		show(tr.T("msg.gmail_connexion.waiting", core.IntParam("minutes", max(1, int64(signInTimeout/time.Minute)))))
	}
	callbackURL, err = waitCallbackResult(ctx, c.environment, received, pasted)
	return callbackURL, redirectURI, err
}

func waitCallbackResult(
	ctx context.Context,
	env connectors.Environment,
	received <-chan string,
	pasted <-chan string,
) (callbackURL string, err error) {
	// Wait uses the environment clock/sleep hook so timeout tests never stall.
	waitCtx, cancelWait := context.WithCancel(ctx)
	defer cancelWait()
	timedOut := make(chan error, 1)
	go func() {
		timedOut <- env.Wait(waitCtx, signInTimeout)
	}()

	for {
		select {
		case raw := <-received:
			return raw, nil
		case line, ok := <-pasted:
			if !ok {
				pasted = nil
				continue
			}
			if strings.Contains(line, "code=") || strings.Contains(line, "error=") {
				return strings.TrimSpace(line), nil
			}
		case waitErr := <-timedOut:
			if ctx.Err() != nil || waitErr != nil {
				return "", signInCanceledError(ctx, waitErr)
			}
			return "", authFailure(env.Translator.M("msg.gmail_connexion.timeout"))
		case <-ctx.Done():
			return "", signInCanceledError(ctx, nil)
		}
	}
}

func signInCanceledError(ctx context.Context, waitErr error) error {
	failure := &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: "the sign-in was given up: nothing was stored",
	}
	return failure.WithContextCause(cmp.Or(context.Cause(ctx), ctx.Err(), waitErr))
}

func (c *Connector) exchangeAuthCode(
	ctx context.Context,
	app settings,
	callbackURL, redirectURI, expectedState, verifier string,
) (core.ConnectorToken, error) {
	tr := c.environment.Translator
	code, err := extractCallbackCode(callbackURL, expectedState, tr)
	if err != nil {
		return core.ConnectorToken{}, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {app.clientID},
		"client_secret": {app.clientSecret},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	request := connectors.Request{
		Method:      http.MethodPost,
		URL:         tokenURL,
		ContentType: "application/x-www-form-urlencoded",
		ReadOnly:    true,
		Body:        []byte(form.Encode()),
	}
	var answer tokenAnswer
	response, err := c.api.http.DoJSON(ctx, request, &answer)
	if err != nil {
		return core.ConnectorToken{}, oauthFailure(err, response, "msg.gmail_connexion.google_refused", tr)
	}
	if answer.Access == "" {
		return core.ConnectorToken{}, authFailure(tr.T(
			"msg.gmail_connexion.google_refused",
			core.StringParam("detail", formatOAuthError("", "", response.Status)),
		))
	}
	if missing := missingRequiredScopes(answer.Scope, c.scopes()); len(missing) > 0 {
		return core.ConnectorToken{}, authFailure(tr.T(
			"msg.gmail_connexion.rights_missing",
			core.StringParam("scopes", strings.Join(missing, ", ")),
		))
	}
	return answer.token(core.ConnectorToken{}, c.environment.Clock.Now()), nil
}

func authorizationURL(clientID, redirectURI, state, verifier string, scopes []string) string {
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	params := url.Values{
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"scope":                 {strings.Join(scopes, " ")},
		"access_type":           {"offline"},
		"prompt":                {"consent"},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	return authURL + "?" + params.Encode()
}

func extractCallbackCode(rawAddress, expectedState string, tr *core.Translator) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawAddress))
	if err != nil {
		return "", authFailure(tr.T("msg.gmail_connexion.no_code"))
	}
	q := parsed.Query()
	if errVal := q.Get("error"); errVal != "" {
		return "", authFailure(tr.T("msg.gmail_connexion.google_refused", core.StringParam("detail", errVal)))
	}
	if q.Get("state") != expectedState {
		return "", authFailure(tr.T("msg.gmail_connexion.state_mismatch"))
	}
	code := q.Get("code")
	if code == "" {
		return "", authFailure(tr.T("msg.gmail_connexion.no_code"))
	}
	return code, nil
}

func missingRequiredScopes(grantedText string, scopes []string) []string {
	granted := map[string]bool{}
	for _, s := range strings.Fields(grantedText) {
		granted[s] = true
	}
	var missing []string
	for _, req := range scopes {
		if !granted[req] {
			missing = append(missing, req[strings.LastIndex(req, "/")+1:])
		}
	}
	return missing
}

func randomURLToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", &core.ConnectorError{Code: core.CodeExternal, Reason: "cryptographic randomness unavailable"}
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
