// OAuth 2.0 scope selection, token refresh and rights inspection for Lark (Feishu).
package lark

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	oauthTokenPath   = "/open-apis/authen/v2/oauth/token"
	defaultTokenLife = 3600
	maxTokenLife     = 366 * 24 * 3600
)

var (
	readScopes = []string{
		"offline_access",
		"im:chat:readonly",
		"im:message:readonly",
		"im:message.p2p_msg:get_as_user",
		"im:message.group_msg:get_as_user",
		"im:resource",
		"contact:user.base:readonly",
	}
	sendScopes = []string{
		"im:message",
		"im:message.send_as_user",
	}
	oauthCodePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`)
)

func requestedScopes(directSend bool) []string {
	scopes := make([]string, 0, len(readScopes)+len(sendScopes))
	scopes = append(scopes, readScopes...)
	if directSend {
		scopes = append(scopes, sendScopes...)
	}
	return scopes
}

type renewer struct {
	environment connectors.Environment
	settings    settings
	http        *connectors.Client
}

func (r renewer) renew(ctx context.Context, current core.ConnectorToken) (core.ConnectorToken, error) {
	tr := r.environment.Translator
	if current.Refresh == "" {
		return core.ConnectorToken{}, authFailure(tr.M("msg.lark.expired_no_refresh_relaunch"))
	}
	payload := struct {
		GrantType    string `json:"grant_type"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		RefreshToken string `json:"refresh_token"`
	}{
		GrantType:    "refresh_token",
		ClientID:     r.settings.clientID,
		ClientSecret: r.settings.clientSecret,
		RefreshToken: current.Refresh,
	}
	return exchangeTokenRequest(ctx, r.http, r.settings.apiBase+oauthTokenPath, payload, current,
		"msg.lark.renewal_refused", r.environment.Clock.Now(), tr)
}

type tokenAnswer struct {
	Code             int    `json:"code"`
	Msg              string `json:"msg"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
	Access           string `json:"access_token"`
	Refresh          string `json:"refresh_token"`
	ExpiresIn        any    `json:"expires_in"`
	Scope            string `json:"scope"`
}

func (a tokenAnswer) toToken(replaced core.ConnectorToken, now time.Time) core.ConnectorToken {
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

func exchangeTokenRequest(
	ctx context.Context,
	client *connectors.Client,
	tokenURL string,
	payload any,
	replaced core.ConnectorToken,
	msgKey string,
	now time.Time,
	tr *core.Translator,
) (core.ConnectorToken, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return core.ConnectorToken{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "OAuth token request could not be encoded",
		}
	}
	// ReadOnly is false so a rotating refresh token or one-time auth code is never replayed.
	request := connectors.Request{
		Method:      http.MethodPost,
		URL:         tokenURL,
		ContentType: "application/json; charset=utf-8",
		ReadOnly:    false,
		Body:        encoded,
	}
	var answer tokenAnswer
	response, err := client.DoJSON(ctx, request, &answer)
	if err != nil {
		return core.ConnectorToken{}, oauthTokenFailure(err, response, msgKey, tr)
	}
	if answer.Code != 0 || answer.Error != "" {
		return core.ConnectorToken{}, oauthEnvelopeFailure(answer, response.Status, msgKey, tr)
	}
	if answer.Access == "" {
		return core.ConnectorToken{}, certain(client.UnreadableReply(request, response.Status))
	}
	return answer.toToken(replaced, now), nil
}

func oauthTokenFailure(err error, response *connectors.Response, msgKey string, tr *core.Translator) error {
	var failure *core.ConnectorError
	if !errors.As(err, &failure) {
		return certain(err)
	}
	if failure.Status == http.StatusTooManyRequests {
		return failure
	}
	if response == nil || failure.Status < 400 || failure.Status >= 500 {
		return certain(failure)
	}
	var answer tokenAnswer
	if json.Unmarshal(response.Body, &answer) != nil {
		return &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Status: failure.Status,
			Reason: tr.M(msgKey, core.StringParam("detail",
				tr.T("msg.lark.not_json_http", core.IntParam("status", int64(failure.Status))))),
		}
	}
	return oauthEnvelopeFailure(answer, failure.Status, msgKey, tr)
}

func oauthEnvelopeFailure(answer tokenAnswer, status int, msgKey string, tr *core.Translator) error {
	if answer.Code == larkCodeRateLimit {
		return &core.ConnectorError{
			Code:       core.CodeRateLimited,
			Status:     status,
			RemoteCode: strconv.Itoa(answer.Code),
			Reason:     tr.T("msg.lark.api_error", core.IntParam("code", int64(answer.Code))),
		}
	}
	code := safeOAuthCode(answer.Error)
	if code == "" && answer.Code != 0 {
		code = strconv.Itoa(answer.Code)
	}
	detail := code
	if detail == "" {
		detail = "HTTP " + strconv.Itoa(status)
	}
	return &core.ConnectorError{
		Code:       core.CodeAuthRequired,
		Status:     status,
		RemoteCode: code,
		Reason:     tr.M(msgKey, core.StringParam("detail", detail)),
	}
}

func safeOAuthCode(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if oauthCodePattern.MatchString(trimmed) {
		return trimmed
	}
	return ""
}

func tokenRights(token core.ConnectorToken, env connectors.Environment) core.ConnectorRights {
	tr, now := env.Translator, env.Clock.Now()
	rights := core.ConnectorRights{Scopes: core.ShortScopes(token.Scope)}
	if !token.ExpiresAt.IsZero() {
		rights.ExpiresAt = core.ToUTCISO(token.ExpiresAt)
	}
	refusal := core.TokenRefusalText(token.RefusedAt, Name, env.Account, zone(env.Config), tr)
	switch {
	case refusal != "":
		rights.Problem = refusal
	case token.Access == "" || (token.Expired(now) && token.Refresh == ""):
		rights.Problem = tr.T("msg.lark.expired_no_refresh")
	}
	rights.Valid = rights.Problem == ""
	return rights
}

func zone(config core.Config) *time.Location {
	if config == nil {
		return nil
	}
	name, _ := config.Value("general", core.KeyTimezone)
	loc, err := core.LoadLocation(name)
	if err != nil {
		return nil
	}
	return loc
}
