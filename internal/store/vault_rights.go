// No network call and never a secret value.

//nolint:misspell // the secret nature names shared with Python are French, byte for byte
package store

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// Never holds a secret value.
type ConnectorRights struct {
	Valid     *bool
	ExpiresAt *string
	Scopes    []string
	Err       *string
}

// The fallback when the rights cannot be read at all: the caller warns with the same sentence.
func rightsUnreadable(tr *core.Translator, typeName string) (ConnectorRights, bool) {
	text := tr.T("msg.services_etat.rights_unreadable", core.StringParam("erreur", typeName))
	return ConnectorRights{Scopes: []string{}, Err: &text}, true
}

func tokenText(token map[string]any, key string) (string, bool) {
	value, ok := token[key]
	if !ok || value == nil {
		return "", false
	}
	switch v := value.(type) {
	case string:
		return v, v != ""
	case bool:
		if v {
			return "1", true
		}
		return "", false
	case float64:
		if v != 0 {
			return strconv.FormatFloat(v, 'f', -1, 64), true
		}
		return "", false
	case int64:
		if v != 0 {
			return strconv.FormatInt(v, 10), true
		}
		return "", false
	default:
		return "", false
	}
}

// expires_at is in epoch seconds.
func tokenExpirySeconds(token map[string]any) (float64, bool, error) {
	value, present := token["expires_at"]
	if !present || value == nil {
		return 0, false, nil
	}
	switch v := value.(type) {
	case float64:
		return v, true, nil
	case int64:
		return float64(v), true, nil
	default:
		return 0, true, fmt.Errorf("expires_at is not a number")
	}
}

// Only picked fields of the token are answered.
func (d *DB) tokenRights(ctx context.Context, provider string, now time.Time, tr *core.Translator, loc *time.Location) (ConnectorRights, bool) {
	rights, _, unreadable := d.tokenRightsForAccount(ctx, provider, "", now, tr, loc)
	return rights, unreadable
}

func (d *DB) tokenRightsForAccount(ctx context.Context, provider, account string, now time.Time, tr *core.Translator, loc *time.Location) (ConnectorRights, map[string]any, bool) {
	token, err := NewVault(d, account).Read(ctx, provider, "jeton") //nolint:misspell // stored nature name, shared with Python
	if err != nil {
		r, u := rightsUnreadable(tr, fmt.Sprintf("%T", err))
		return r, nil, u
	}
	if token == nil {
		key := "msg.m365_auth.not_connected"
		switch provider {
		case "gmail":
			key = "msg.gmail_auth.not_connected"
		case "lark":
			key = "msg.lark.not_connected"
		}
		text := tr.M(key)
		valid := false
		return ConnectorRights{Valid: &valid, Scopes: []string{}, Err: &text}, nil, false
	}
	scopeText, _ := token["scope"].(string)
	rights := ConnectorRights{Scopes: core.ShortScopes(scopeText)}
	expiresAt, present, perr := tokenExpirySeconds(token)
	if perr != nil {
		r, u := rightsUnreadable(tr, "TypeError")
		return r, nil, u
	}
	if present {
		text := core.ToUTCISO(time.Unix(int64(expiresAt), 0).UTC())
		rights.ExpiresAt = &text
	}
	access, _ := tokenText(token, "access_token")
	refresh, _ := tokenText(token, "refresh_token")
	expired := float64(now.Unix()) >= expiresAt-core.TokenRenewalMargin.Seconds()
	valid := access != "" && (!expired || refresh != "")
	refusedAt, _ := token["refuse_le"].(string)
	if refused := core.TokenRefusalText(refusedAt, provider, account, loc, tr); refused != "" {
		text := refused
		rights.Err = &text
		valid = false
	} else if !valid {
		key := "msg.m365_auth.token_empty"
		if access != "" {
			key = "msg.m365_auth.token_expired"
		}
		switch provider {
		case "gmail":
			key = "msg.gmail_auth.expired_no_refresh"
		case "lark":
			key = "msg.lark.expired_no_refresh"
		}
		text := tr.T(key)
		rights.Err = &text
	}
	rights.Valid = &valid
	return rights, token, false
}

// The app secret read here is never to be shown.
func (d *DB) appSettings(ctx context.Context, provider string) (map[string]string, bool, error) {
	return d.appSettingsForAccount(ctx, provider, "")
}

func (d *DB) appSettingsForAccount(ctx context.Context, provider, account string) (map[string]string, bool, error) {
	value, err := NewVault(d, account).Read(ctx, provider, "app")
	if err != nil {
		return nil, false, err
	}
	if value == nil {
		return nil, false, nil
	}
	out := map[string]string{}
	for key, item := range value {
		text := ""
		if item != nil {
			text = fmt.Sprintf("%v", item)
		}
		out[strings.ToUpper(strings.TrimSpace(key))] = text
	}
	return out, true, nil
}

func (d *DB) appRights(ctx context.Context, provider string, tr *core.Translator) (ConnectorRights, bool) {
	settings, present, err := d.appSettings(ctx, provider)
	if err != nil {
		return rightsUnreadable(tr, fmt.Sprintf("%T", err))
	}
	direct := present && strings.ToLower(strings.TrimSpace(settings["ENVOI"])) == "direct"
	switch provider {
	case "imap":
		return appRightsIMAP(settings, present, direct, tr)
	case "jmap":
		return appRightsJMAP(settings, present, direct, tr)
	case "caldav":
		return appRightsCalDAV(settings, present, direct, tr)
	case "sms_gateway":
		return appRightsSMSGateway(settings, present, direct, tr)
	case "whatsapp":
		return appRightsWhatsApp(settings, present, direct, tr)
	case "gmessages":
		return appRightsGmessages(settings, present, direct, tr)
	case "mattermost":
		return appRightsMattermost(settings, present, direct, tr)
	case "bluesky":
		return appRightsBluesky(settings, present, direct, tr)
	case "slack":
		return appRightsSlack(settings, present, direct, tr)
	default:
		return rightsUnreadable(tr, "ErreurUsage")
	}
}

func appRightsFail(text string) (ConnectorRights, bool) {
	valid := false
	return ConnectorRights{Valid: &valid, Scopes: []string{}, Err: &text}, false
}

func appRightsIMAP(settings map[string]string, present, direct bool, tr *core.Translator) (ConnectorRights, bool) {
	if !present {
		return appRightsFail(tr.M("msg.imap_auth.env_file_missing"))
	}
	if settings["IMAP_HOST"] == "" || settings["IMAP_USER"] == "" || settings["IMAP_PASSWORD"] == "" {
		return appRightsFail(tr.M("msg.imap_auth.required_settings"))
	}
	for _, key := range []string{"IMAP_PORT", "SMTP_PORT"} {
		if raw := strings.TrimSpace(settings[key]); raw != "" {
			if _, perr := strconv.Atoi(raw); perr != nil {
				return appRightsFail(tr.T("msg.imap_auth.invalid_port"))
			}
		}
	}
	scopes := []string{"imap:read", "imap:drafts"}
	if direct {
		scopes = append(scopes, "smtp:send")
	}
	valid := true
	return ConnectorRights{Valid: &valid, Scopes: scopes}, false
}

func appRightsJMAP(settings map[string]string, present, direct bool, tr *core.Translator) (ConnectorRights, bool) {
	if !present || strings.TrimSpace(settings["JMAP_TOKEN"]) == "" {
		return appRightsFail(tr.M("msg.jmap.settings_missing", core.StringParam("cles", "JMAP_TOKEN")))
	}
	scopes := []string{"jmap:read", "jmap:drafts"}
	if direct {
		scopes = append(scopes, "jmap:send")
	}
	valid := true
	return ConnectorRights{Valid: &valid, Scopes: scopes}, false
}

func appRightsCalDAV(settings map[string]string, present, direct bool, tr *core.Translator) (ConnectorRights, bool) {
	required := []string{"CALDAV_URL", "CALDAV_USER", "CALDAV_PASSWORD"}
	missing := missingSettings(settings, present, required)
	if len(missing) > 0 {
		return appRightsFail(tr.M("msg.caldav.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))))
	}
	scopes := []string{"caldav:read"}
	if direct {
		scopes = append(scopes, "caldav:write")
	}
	valid := true
	return ConnectorRights{Valid: &valid, Scopes: scopes}, false
}

func appRightsSMSGateway(settings map[string]string, present, direct bool, tr *core.Translator) (ConnectorRights, bool) {
	required := []string{"SMS_GATEWAY_URL", "SMS_GATEWAY_USER", "SMS_GATEWAY_PASSWORD"}
	missing := missingSettings(settings, present, required)
	if len(missing) > 0 {
		return appRightsFail(tr.M("msg.sms_gateway.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))))
	}
	scopes := []string{"sms:read"}
	if direct {
		scopes = append(scopes, "sms:send")
	}
	valid := true
	return ConnectorRights{Valid: &valid, Scopes: scopes}, false
}

func appRightsWhatsApp(settings map[string]string, present, direct bool, tr *core.Translator) (ConnectorRights, bool) {
	if !present || strings.TrimSpace(settings["WHATSAPP_URL"]) == "" {
		return appRightsFail(tr.M("msg.whatsapp.settings_missing", core.StringParam("cles", "WHATSAPP_URL")))
	}
	scopes := []string{"whatsapp:read"}
	if direct {
		scopes = append(scopes, "whatsapp:send")
	}
	valid := true
	return ConnectorRights{Valid: &valid, Scopes: scopes}, false
}

func appRightsGmessages(settings map[string]string, present, direct bool, tr *core.Translator) (ConnectorRights, bool) {
	required := []string{"GMESSAGES_URL", "GMESSAGES_TOKEN"}
	missing := missingSettings(settings, present, required)
	if len(missing) > 0 {
		return appRightsFail(tr.M("msg.gmessages.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))))
	}
	scopes := []string{"gmessages:read"}
	if direct {
		scopes = append(scopes, "gmessages:send")
	}
	valid := true
	return ConnectorRights{Valid: &valid, Scopes: scopes}, false
}

func appRightsMattermost(settings map[string]string, present, direct bool, tr *core.Translator) (ConnectorRights, bool) {
	required := []string{"MATTERMOST_URL", "MATTERMOST_TOKEN"}
	missing := missingSettings(settings, present, required)
	if len(missing) > 0 {
		return appRightsFail(tr.M("msg.mattermost.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))))
	}
	scopes := []string{"mattermost:read"}
	if direct {
		scopes = append(scopes, "mattermost:write")
	}
	valid := true
	return ConnectorRights{Valid: &valid, Scopes: scopes}, false
}

func appRightsBluesky(settings map[string]string, present, direct bool, tr *core.Translator) (ConnectorRights, bool) {
	required := []string{"BLUESKY_HANDLE", "BLUESKY_APP_PASSWORD"}
	missing := missingSettings(settings, present, required)
	if len(missing) > 0 {
		return appRightsFail(tr.M("msg.bluesky.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))))
	}
	scopes := []string{"bluesky:read"}
	if direct {
		scopes = append(scopes, "bluesky:write")
	}
	valid := true
	return ConnectorRights{Valid: &valid, Scopes: scopes}, false
}

func appRightsSlack(settings map[string]string, present, direct bool, tr *core.Translator) (ConnectorRights, bool) {
	required := []string{"SLACK_TOKEN"}
	missing := missingSettings(settings, present, required)
	if len(missing) > 0 {
		return appRightsFail(tr.M("msg.slack.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))))
	}
	scopes := []string{"slack:read"}
	if direct {
		scopes = append(scopes, "slack:write")
	}
	valid := true
	return ConnectorRights{Valid: &valid, Scopes: scopes}, false
}

func missingSettings(settings map[string]string, present bool, required []string) []string {
	missing := []string{}
	for _, key := range required {
		if !present || strings.TrimSpace(settings[key]) == "" {
			missing = append(missing, key)
		}
	}
	return missing
}

// No network call. The second result is true when the rights are unreadable at all: the caller warns.
func (d *DB) ConnectorRights(ctx context.Context, provider string, now time.Time, tr *core.Translator, loc *time.Location) (ConnectorRights, bool) {
	descriptor, _ := core.ConnectorDescriptorOf(provider)
	switch descriptor.State {
	case core.StateDemo:
		valid := true
		return ConnectorRights{Valid: &valid, Scopes: []string{}}, false
	case core.StateM365, core.StateGmail, core.StateLark:
		return d.tokenRights(ctx, provider, now, tr, loc)
	case core.StateIMAP, core.StateSMS, core.StateBridge, core.StateJMAP, core.StateCalDAV, core.StateMattermost, core.StateBluesky, core.StateSlack:
		return d.appRights(ctx, provider, tr)
	default:
		return rightsUnreadable(tr, "ErreurUsage")
	}
}
