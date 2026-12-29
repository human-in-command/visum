// Interactive OAuth 2.0 PKCE sign-in with local loopback listener and paste fallback.
package lark

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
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
	authorizePath = "/open-apis/authen/v1/authorize"
	signInTimeout = 600 * time.Second
)

func (c *Connector) SignIn(ctx context.Context, show func(line string)) (core.ConnectorRights, error) {
	return c.SignInWithPaste(ctx, show, nil)
}

func (c *Connector) SignInWithPaste(
	ctx context.Context,
	show func(line string),
	pasted <-chan string,
) (core.ConnectorRights, error) {
	state, err := randomURLToken(24)
	if err != nil {
		return core.ConnectorRights{}, err
	}
	verifier, err := randomURLToken(64)
	if err != nil {
		return core.ConnectorRights{}, err
	}
	callbackURL, err := c.awaitCallback(ctx, state, verifier, show, pasted)
	if err != nil {
		return core.ConnectorRights{}, err
	}
	token, err := c.exchangeAuthCode(ctx, callbackURL, state, verifier)
	if err != nil {
		return core.ConnectorRights{}, err
	}
	if err := c.tokens.Store(ctx, token); err != nil {
		return core.ConnectorRights{}, err
	}
	c.forgetOwner()
	return c.Rights(ctx)
}

func (c *Connector) scopes() []string {
	return requestedScopes(c.settings.directSend)
}

func (c *Connector) listenCallback() (net.Listener, error) {
	if c.listen != nil {
		return c.listen("tcp", c.settings.redirectListenAddr)
	}
	return net.Listen("tcp", c.settings.redirectListenAddr)
}

func (c *Connector) awaitCallback(
	ctx context.Context,
	state, verifier string,
	show func(line string),
	pasted <-chan string,
) (string, error) {
	tr := c.tr
	received := make(chan string, 1)
	pasteOnly := false

	ln, err := c.listenCallback()
	if err != nil {
		if pasted == nil {
			return "", &core.ConnectorError{
				Code:   core.CodeExternal,
				Reason: tr.T("msg.lark.callback_listen_failed"),
			}
		}
		pasteOnly = true
	} else {
		srv := &http.Server{
			ReadHeaderTimeout: 5 * time.Second,
			Handler:           callbackHandler(c.settings.redirectPath, tr, received),
		}
		go func() { _ = srv.Serve(ln) }()
		defer func() {
			shutCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = srv.Shutdown(shutCtx)
			_ = ln.Close()
		}()
	}

	if show != nil {
		if pasteOnly {
			show(tr.T("msg.lark.paste_fallback"))
		}
		show(tr.T("msg.lark.open_url"))
		show(authorizationURL(c.settings.authBase, c.settings.clientID, c.settings.redirectURI,
			state, verifier, c.scopes()))
		show(tr.T("msg.lark.waiting", core.IntParam("minutes", max(1, int64(signInTimeout/time.Minute)))))
	}
	return waitCallbackResult(ctx, c.environment, received, pasted)
}

func callbackHandler(expectedPath string, tr *core.Translator, received chan<- string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != expectedPath || !strings.Contains(r.URL.RawQuery, "state=") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, tr.T("msg.lark.browser_done"))
		select {
		case received <- r.URL.RequestURI():
		default:
		}
	})
}

func waitCallbackResult(
	ctx context.Context,
	env connectors.Environment,
	received <-chan string,
	pasted <-chan string,
) (string, error) {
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
			return "", authFailure(env.Translator.M("msg.lark.timeout"))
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
	callbackURL, expectedState, verifier string,
) (core.ConnectorToken, error) {
	code, err := extractCallbackCode(callbackURL, expectedState, c.tr)
	if err != nil {
		return core.ConnectorToken{}, err
	}
	payload := struct {
		GrantType    string `json:"grant_type"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		Code         string `json:"code"`
		RedirectURI  string `json:"redirect_uri"`
		CodeVerifier string `json:"code_verifier"`
	}{
		GrantType:    "authorization_code",
		ClientID:     c.settings.clientID,
		ClientSecret: c.settings.clientSecret,
		Code:         code,
		RedirectURI:  c.settings.redirectURI,
		CodeVerifier: verifier,
	}
	token, err := exchangeTokenRequest(ctx, c.api.http, c.settings.apiBase+oauthTokenPath, payload,
		core.ConnectorToken{}, "msg.lark.oauth_refused", c.environment.Clock.Now(), c.tr)
	if err != nil {
		return core.ConnectorToken{}, err
	}
	if missing := missingRequiredScopes(token.Scope, c.scopes()); len(missing) > 0 {
		return core.ConnectorToken{}, authFailure(c.tr.T(
			"msg.lark.rights_missing",
			core.StringParam("scopes", strings.Join(missing, ", ")),
		))
	}
	return token, nil
}

func authorizationURL(authBase, clientID, redirectURI, state, verifier string, scopes []string) string {
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	params := url.Values{
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"scope":                 {strings.Join(scopes, " ")},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	return authBase + authorizePath + "?" + params.Encode()
}

func extractCallbackCode(rawAddress, expectedState string, tr *core.Translator) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawAddress))
	if err != nil {
		return "", authFailure(tr.T("msg.lark.no_code"))
	}
	q := parsed.Query()
	if errVal := q.Get("error"); errVal != "" {
		detail := safeOAuthCode(errVal)
		if detail == "" {
			detail = "oauth_error"
		}
		return "", authFailure(tr.T("msg.lark.oauth_refused", core.StringParam("detail", detail)))
	}
	if q.Get("state") != expectedState {
		return "", authFailure(tr.T("msg.lark.state_mismatch"))
	}
	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		return "", authFailure(tr.T("msg.lark.no_code"))
	}
	return code, nil
}

func missingRequiredScopes(grantedText string, required []string) []string {
	granted := map[string]bool{}
	for _, s := range strings.Fields(grantedText) {
		granted[s] = true
	}
	var missing []string
	for _, req := range required {
		if !granted[req] {
			missing = append(missing, req)
		}
	}
	return missing
}

func randomURLToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "cryptographic randomness unavailable",
		}
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
