// The renewal of the token of the owner, and what is told of the connection without a call (ported from
// `assistant/connecteurs/m365/auth.py`). When to renew is the rule of connectors.TokenKeeper; here is only how
// Microsoft is asked, and what its refusal means.

package m365

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	loginRoot = "https://login.microsoftonline.com/"
	// defaultScopes is what a token that does not name its scopes is renewed for (`auth.SCOPES_DEFAUT`). Asking for a
	// scope the administrator did not consent to would break the connection: nothing is added here.
	defaultScopes = "openid profile offline_access email User.Read Calendars.Read Mail.Read Chat.Read " +
		"ChannelMessage.Read.All Channel.ReadBasic.All Team.ReadBasic.All Files.Read.All Sites.Read.All " +
		"Contacts.Read People.Read Tasks.Read Presence.Read Notes.Read Mail.Send Chat.ReadWrite User.ReadBasic.All"

	defaultTokenLife = 3600            // seconds, when the answer does not say
	maxTokenLife     = 366 * 24 * 3600 // seconds: beyond, the answer makes no sense
)

// renewer asks Microsoft for a new access token.
type renewer struct {
	environment connectors.Environment
	http        *connectors.Client
}

// renew is a connectors.TokenRenewal. The request is a read: it changes nothing a person can see.
func (r renewer) renew(ctx context.Context, current core.ConnectorToken) (core.ConnectorToken, error) {
	application, err := loadSettings(r.environment)
	if err != nil {
		return core.ConnectorToken{}, err
	}
	tr := r.environment.Translator
	if current.Refresh == "" {
		return core.ConnectorToken{}, authFailure(tr.T("msg.m365_auth.token_expired_login"))
	}
	scope := current.Scope
	if scope == "" {
		scope = defaultScopes
	}
	// Never more than the levels allow, and never more than the token holds.
	file, _ := r.environment.Config.(*core.INIFile)
	parts, err := core.ProviderParts(file, Name)
	if err != nil {
		return core.ConnectorToken{}, &core.AppError{Code: core.CodeConfigInvalid, Reason: err.Error()}
	}
	scope = scopesWithin(scope, parts)
	request := application.request("token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {current.Refresh},
		"scope": {scope}})
	var answer tokenAnswer
	response, err := r.http.DoJSON(ctx, request, &answer)
	if err != nil {
		failure := renewalFailure(err, response, tr)
		var refused *core.ConnectorError
		if parts.Chosen() && errors.As(failure, &refused) && refused.Code == core.CodeAuthRequired {
			refused.Reason = tr.T("msg.m365_auth.reduced_refused", core.StringParam("detail", refused.Reason))
		}
		return core.ConnectorToken{}, failure
	}
	if answer.Access == "" {
		return core.ConnectorToken{}, r.http.UnreadableReply(request, response.Status)
	}
	return answer.token(current, r.environment.Clock.Now()), nil
}

// request asks an endpoint of the sign-in service of the organization. It changes nothing a person can see.
func (s settings) request(endpoint string, form url.Values) connectors.Request {
	form.Set("client_id", s.client)
	return connectors.Request{Method: http.MethodPost, URL: loginRoot + escapeID(s.tenant) + "/oauth2/v2.0/" + endpoint,
		ContentType: "application/x-www-form-urlencoded", ReadOnly: true, Body: []byte(form.Encode()),
		HidePath: true} // it holds the tenant
}

// tokenAnswer is what the token endpoint gives.
type tokenAnswer struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	ExpiresIn any    `json:"expires_in"` // a number, or its text
	Scope     string `json:"scope"`
}

// token is the token to keep. What the answer leaves out is kept from the one it replaces.
func (a tokenAnswer) token(replaced core.ConnectorToken, now time.Time) core.ConnectorToken {
	life := int64(defaultTokenLife)
	if told := wire.Int64(a.ExpiresIn); told != nil && *told > 0 && *told < maxTokenLife {
		life = *told
	}
	token := core.ConnectorToken{Access: a.Access, Refresh: a.Refresh, Scope: a.Scope,
		ExpiresAt: now.Add(time.Duration(life) * time.Second)}
	if token.Refresh == "" {
		token.Refresh = replaced.Refresh
	}
	if token.Scope == "" {
		token.Scope = replaced.Scope
	}
	return token
}

// renewalFailure tells a refused renewal.
func renewalFailure(err error, response *connectors.Response, tr *core.Translator) error {
	return refusedBy(err, response, func(detail string) string {
		return tr.T("msg.m365_auth.refresh_refused", core.StringParam("detail", detail))
	})
}

// statusCode is the number of a refusal of Microsoft, at the start of its sentence.
var statusCode = regexp.MustCompile(`^AADSTS[0-9]+`)

// refusedBy tells a refusal of the sign-in service by its codes; its sentence, which can name the organization, is never
// quoted. Microsoft refusing is a connection to restore; a service that is down, throttled or out of reach is not, and
// keeps its own code: the owner has nothing to do about it.
func refusedBy(err error, response *connectors.Response, reason func(detail string) string) error {
	var failure *core.ConnectorError
	if response == nil || !errors.As(err, &failure) || failure.Status < 400 || failure.Status >= 500 ||
		failure.Status == http.StatusTooManyRequests {
		return err
	}
	var answer struct {
		Error       string  `json:"error"`
		Description string  `json:"error_description"`
		Codes       []int64 `json:"error_codes"`
	}
	_ = json.Unmarshal(response.Body, &answer) // an answer that is not OAuth is told by its status
	code := providerCode(answer.Error)
	detail := []string{}
	if number := statusCode.FindString(answer.Description); number != "" {
		detail = append(detail, number)
	} else if len(answer.Codes) > 0 {
		detail = append(detail, "AADSTS"+strconv.FormatInt(answer.Codes[0], 10))
	}
	if code != "" {
		detail = append(detail, code)
	}
	if len(detail) == 0 {
		detail = append(detail, "HTTP "+strconv.Itoa(failure.Status))
	}
	return &core.ConnectorError{Code: core.CodeAuthRequired, Status: failure.Status, RemoteCode: code,
		Reason: reason(strings.Join(detail, ", "))}
}

// tokenRights is the state of a stored token (`auth.droits`): what it says, without a call and without its value.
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
	case token.Access == "":
		rights.Problem = tr.T("msg.m365_auth.token_empty")
	case token.Expired(now) && token.Refresh == "":
		rights.Problem = tr.T("msg.m365_auth.token_expired")
	}
	rights.Valid = rights.Problem == ""
	return rights
}

// zone is the zone of the owner, the one of the system when none is set or when it is not known.
func zone(config core.Config) *time.Location {
	if config == nil {
		return nil
	}
	name, _ := config.Value("general", "fuseau")
	location, err := core.LoadLocation(name)
	if err != nil {
		return nil
	}
	return location
}
