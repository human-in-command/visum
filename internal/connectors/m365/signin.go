// Neither the token nor the device code is ever shown.

package m365

import (
	"cmp"
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	// An organization that consents for its members blocks a sign-in that asks for more.
	signInScopes    = defaultScopes + " Calendars.ReadWrite Mail.ReadWrite"
	deviceCodeGrant = "urn:ietf:params:oauth:grant-type:device_code"
	deviceCodePage  = "https://microsoft.com/devicelogin"

	defaultCodeLife = 900 // seconds, when the answer does not say
	maxCodeLife     = 24 * 3600
	defaultInterval = 5 // seconds between two requests, when the answer does not say
	maxInterval     = 300
	slowDownStep    = 5 * time.Second
)

const (
	answerPending  = "authorization_pending"
	answerSlowDown = "slow_down"
)

type deviceCode struct {
	Device    string `json:"device_code"`
	User      string `json:"user_code"`
	Page      string `json:"verification_uri"`
	ExpiresIn any    `json:"expires_in"`
	Interval  any    `json:"interval"`
}

// The stored token is left as it is until a new one is stored.
func (c *Connector) SignIn(ctx context.Context, show func(line string)) (core.ConnectorRights, error) {
	application, err := loadSettings(c.environment)
	if err != nil {
		return core.ConnectorRights{}, err
	}
	parts, err := c.parts()
	if err != nil {
		return core.ConnectorRights{}, &core.AppError{Code: core.CodeConfigInvalid, Reason: err.Error()}
	}
	if err := checkPersonal(application, parts, c.environment.Translator); err != nil {
		return core.ConnectorRights{}, err
	}
	code, err := c.askDeviceCode(ctx, application, scopesWithin(signInScopes, parts))
	if err != nil {
		return core.ConnectorRights{}, err
	}
	tr, life := c.environment.Translator, secondsOf(code.ExpiresIn, defaultCodeLife, maxCodeLife)
	page := code.Page
	if !isHTTPS(page) {
		page = deviceCodePage
	}
	show(tr.T("msg.m365_connexion.open_url", core.StringParam("url", page)))
	show(tr.T("msg.m365_connexion.user_code", core.StringParam("code", code.User)))
	show(tr.T("msg.m365_connexion.waiting", core.IntParam("minutes", max(1, int64(life/time.Minute)))))
	token, err := c.awaitToken(ctx, application, code, life)
	if err != nil {
		return core.ConnectorRights{}, err
	}
	if err := c.tokens.Store(ctx, token); err != nil {
		return core.ConnectorRights{}, err
	}
	c.forgetAccount()
	return c.Rights(ctx)
}

// personalTenant is the tenant of the personal Microsoft accounts, which have no chats or teams.
const personalTenant = "consumers"

// The chat and team rights exist for work and school accounts only: a personal account is refused before any request.
func checkPersonal(application settings, parts core.AccountParts, tr *core.Translator) error {
	if strings.EqualFold(application.tenant, personalTenant) && parts.Chat != core.LevelOff {
		return &core.AppError{Code: core.CodeConfigInvalid, Reason: tr.T("msg.m365_connexion.personal_needs_chat_off")}
	}
	return nil
}

func (c *Connector) askDeviceCode(ctx context.Context, application settings, scopes string) (deviceCode, error) {
	request := application.request("devicecode", url.Values{"scope": {scopes}})
	var code deviceCode
	response, err := c.graph.http.DoJSON(ctx, request, &code)
	if err != nil {
		return deviceCode{}, refusedBy(err, response, c.signInRefusal)
	}
	if code.Device == "" || strings.TrimSpace(code.User) == "" {
		return deviceCode{}, c.graph.http.UnreadableReply(request, response.Status)
	}
	return code, nil
}

func (c *Connector) awaitToken(ctx context.Context, application settings, code deviceCode, life time.Duration) (core.ConnectorToken, error) {
	tr, clock := c.environment.Translator, c.environment.Clock
	interval := secondsOf(code.Interval, defaultInterval, maxInterval)
	for end := clock.Now().Add(life); clock.Now().Before(end); {
		if err := c.environment.Wait(ctx, interval); err != nil {
			failure := &core.ConnectorError{Code: core.CodeExternal, Reason: "the sign-in was given up: nothing was stored"}
			return core.ConnectorToken{}, failure.WithContextCause(cmp.Or(context.Cause(ctx), err))
		}
		var answer tokenAnswer
		response, err := c.graph.http.DoJSON(ctx, application.request("token",
			url.Values{"grant_type": {deviceCodeGrant}, "device_code": {code.Device}}), &answer)
		if err == nil {
			if answer.Access == "" {
				return core.ConnectorToken{}, authFailure(tr.T("msg.m365_connexion.no_access_token"))
			}
			return answer.token(core.ConnectorToken{}, clock.Now()), nil
		}
		refused := refusedBy(err, response, c.signInRefusal)
		switch asFailure(refused).RemoteCode {
		case answerPending:
		case answerSlowDown:
			interval += slowDownStep
		default:
			return core.ConnectorToken{}, refused
		}
	}
	return core.ConnectorToken{}, authFailure(tr.M("msg.m365_connexion.timeout"))
}

func (c *Connector) signInRefusal(detail string) string {
	return c.environment.Translator.T("msg.m365_connexion.microsoft_refused", core.StringParam("detail", detail))
}

// forgetAccount drops what was read of the account: the owner may have signed in with another one.
func (c *Connector) forgetAccount() {
	c.ownerMu.Lock()
	c.owner = nil
	c.ownerMu.Unlock()
	c.foldersMu.Lock()
	c.folders = nil
	c.foldersMu.Unlock()
}

// The device code's life and its interval are both in seconds.
// The default one when the answer is absent or makes no sense.
func secondsOf(told any, byDefault, most int64) time.Duration {
	seconds := byDefault
	if read := wire.Int64(told); read != nil && *read > 0 && *read <= most {
		seconds = *read
	}
	return time.Duration(seconds) * time.Second
}
