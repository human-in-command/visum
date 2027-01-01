// When to renew is connectors.TokenKeeper's rule; this file does the refresh.

package gmail

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	tokenURL      = "https://oauth2.googleapis.com/token"
	scopeCalendar = "https://www.googleapis.com/auth/calendar"

	defaultTokenLife = 3600            // seconds, when the answer does not say
	maxTokenLife     = 366 * 24 * 3600 // seconds: beyond a year the answer makes no sense
)

var defaultScopes = []string{
	"https://www.googleapis.com/auth/gmail.readonly",
	"https://www.googleapis.com/auth/gmail.compose",
	scopeCalendar,
}

type renewer struct {
	environment connectors.Environment
	http        *connectors.Client
}

func (r renewer) renew(ctx context.Context, current core.ConnectorToken) (core.ConnectorToken, error) {
	application, err := loadSettings(r.environment)
	if err != nil {
		return core.ConnectorToken{}, err
	}
	tr := r.environment.Translator
	if current.Refresh == "" {
		return core.ConnectorToken{}, authFailure(tr.M("msg.gmail_auth.expired_no_refresh_relaunch"))
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {application.clientID},
		"client_secret": {application.clientSecret},
		"refresh_token": {current.Refresh},
	}
	request := connectors.Request{
		Method:      http.MethodPost,
		URL:         tokenURL,
		ContentType: "application/x-www-form-urlencoded",
		ReadOnly:    true,
		Body:        []byte(form.Encode()),
	}
	var answer tokenAnswer
	response, err := r.http.DoJSON(ctx, request, &answer)
	if err != nil {
		return core.ConnectorToken{}, renewalFailure(err, response, tr)
	}
	if answer.Access == "" {
		return core.ConnectorToken{}, r.http.UnreadableReply(request, response.Status)
	}
	return answer.token(current, r.environment.Clock.Now()), nil
}

type tokenAnswer struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	ExpiresIn any    `json:"expires_in"`
	Scope     string `json:"scope"`
}

func (a tokenAnswer) token(replaced core.ConnectorToken, now time.Time) core.ConnectorToken {
	life := int64(defaultTokenLife)
	if told := wire.Int64(a.ExpiresIn); told != nil && *told > 0 && *told < maxTokenLife {
		life = *told
	}
	token := core.ConnectorToken{
		Access:    a.Access,
		Refresh:   a.Refresh,
		Scope:     a.Scope,
		ExpiresAt: now.Add(time.Duration(life) * time.Second),
	}
	if token.Refresh == "" {
		token.Refresh = replaced.Refresh
	}
	if token.Scope == "" {
		token.Scope = replaced.Scope
	}
	return token
}

func renewalFailure(err error, response *connectors.Response, tr *core.Translator) error {
	return oauthFailure(err, response, "msg.gmail_auth.renewal_refused", tr)
}

func oauthFailure(err error, response *connectors.Response, msgKey string, tr *core.Translator) error {
	var failure *core.ConnectorError
	if response == nil || !errors.As(err, &failure) || failure.Status < 400 || failure.Status >= 500 ||
		failure.Status == http.StatusTooManyRequests {
		return err
	}
	var answer struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if json.Unmarshal(response.Body, &answer) != nil {
		return &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Status: failure.Status,
			Reason: tr.M(msgKey,
				core.StringParam("detail", tr.T("msg.gmail_auth.not_json_http", core.IntParam("status", int64(failure.Status))))),
		}
	}
	code := providerCode(answer.Error)
	detail := formatOAuthError(code, answer.Description, failure.Status)
	return &core.ConnectorError{
		Code:       core.CodeAuthRequired,
		Status:     failure.Status,
		RemoteCode: code,
		Reason:     tr.M(msgKey, core.StringParam("detail", detail)),
	}
}

func formatOAuthError(code, description string, status int) string {
	line, _, _ := strings.Cut(description, "\n")
	line = strings.TrimSpace(line)
	switch {
	case code != "" && line != "":
		return code + " (" + line + ")"
	case code != "":
		return code
	default:
		return "HTTP " + strconv.Itoa(status)
	}
}

func hasCalendarScope(token core.ConnectorToken) bool {
	for _, raw := range strings.Fields(token.Scope) {
		if raw == scopeCalendar {
			return true
		}
		short := raw[strings.LastIndex(raw, "/")+1:]
		if short == "calendar" || short == "calendar.events" {
			return true
		}
	}
	return false
}

func tokenRights(token core.ConnectorToken, environment connectors.Environment) core.ConnectorRights {
	tr, now := environment.Translator, environment.Clock.Now()
	rights := core.ConnectorRights{Scopes: core.ShortScopes(token.Scope)}
	if !token.ExpiresAt.IsZero() {
		rights.ExpiresAt = core.ToUTCISO(token.ExpiresAt)
	}
	refusal := core.TokenRefusalText(token.RefusedAt, Name, environment.Account, zone(environment.Config), tr)
	switch {
	case refusal != "":
		rights.Problem = refusal
	case token.Access == "" || (token.Expired(now) && token.Refresh == ""):
		rights.Problem = tr.T("msg.gmail_auth.expired_no_refresh")
	}
	rights.Valid = rights.Problem == ""
	return rights
}

func zone(config core.Config) *time.Location {
	if config == nil {
		return nil
	}
	name, _ := config.Value("general", core.KeyTimezone)
	location, err := core.LoadLocation(name)
	if err != nil {
		return nil
	}
	return location
}
