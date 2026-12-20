// The connector rights `state` shows, derived from the vault (ported from the `droits` readers of
// the connector auth modules): validity, access-token expiry, short scope names and an error
// sentence — with no network call and never a secret value.

//nolint:misspell // the secret nature names shared with Python are French, byte for byte
package store

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// ConnectorRights is what `state` shows of the active connector's rights: validity, access-token
// expiry, short scope names and an error sentence. Never a secret value.
type ConnectorRights struct {
	Valid     *bool
	ExpiresAt *string
	Scopes    []string
	Err       *string
}

// rightsUnreadable is the `state` fallback when the rights cannot be read at all: the second result
// tells the caller to warn with the same sentence.
func rightsUnreadable(tr *core.Translator, typeName string) (ConnectorRights, bool) {
	text := tr.T("msg.services_etat.rights_unreadable", core.StringParam("erreur", typeName))
	return ConnectorRights{Scopes: []string{}, Err: &text}, true
}

// tokenText reads a token field as text, false when absent or not a simple value.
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

// tokenExpirySeconds reads expires_at as epoch seconds, false when absent; a present non-numeric
// value is reported separately by the caller.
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

// shortScopes is the sorted short names of a scope string (`Mail.Read` out of its URL prefix).
func shortScopes(scopeText string) []string {
	seen := map[string]bool{}
	for _, scope := range strings.Fields(scopeText) {
		parts := strings.Split(scope, "/")
		seen[parts[len(parts)-1]] = true
	}
	out := make([]string, 0, len(seen))
	for scope := range seen {
		out = append(out, scope)
	}
	sort.Strings(out)
	return out
}

// tokenRights is the m365/gmail rights reading (`droits` of their auth modules), picked fields only.
func (d *DB) tokenRights(ctx context.Context, provider string, now time.Time, tr *core.Translator, loc *time.Location) (ConnectorRights, bool) {
	rights, _, unreadable := d.tokenRightsForAccount(ctx, provider, "", now, tr, loc)
	return rights, unreadable
}

// tokenRightsForAccount reads token rights for a specific vault account, returning the decoded token
// alongside the rights for connector-specific checks (such as Gmail calendar scope presence).
func (d *DB) tokenRightsForAccount(ctx context.Context, provider, account string, now time.Time, tr *core.Translator, loc *time.Location) (ConnectorRights, map[string]any, bool) {
	token, err := NewVault(d, account).Read(ctx, provider, "jeton") //nolint:misspell // stored nature name, shared with Python
	if err != nil {
		r, u := rightsUnreadable(tr, fmt.Sprintf("%T", err))
		return r, nil, u
	}
	if token == nil {
		key := "msg.m365_auth.not_connected"
		if provider == "gmail" {
			key = "msg.gmail_auth.not_connected"
		}
		text := tr.M(key)
		valid := false
		return ConnectorRights{Valid: &valid, Scopes: []string{}, Err: &text}, nil, false
	}
	scopeText, _ := token["scope"].(string)
	rights := ConnectorRights{Scopes: shortScopes(scopeText)}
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
	expired := float64(now.Unix()) >= expiresAt-120
	valid := access != "" && (!expired || refresh != "")
	if refused := vaultRefusalTextForAccount(tr, token, provider, account, loc); refused != "" {
		text := refused
		rights.Err = &text
		valid = false
	} else if !valid {
		key := "msg.m365_auth.token_empty"
		if access != "" {
			key = "msg.m365_auth.token_expired"
		}
		if provider == "gmail" {
			key = "msg.gmail_auth.expired_no_refresh"
		}
		text := tr.T(key)
		rights.Err = &text
	}
	rights.Valid = &valid
	return rights, token, false
}

// vaultRefusalTextForAccount is `coffre.texte_refus` for a vault account: the refusal sentence, or "".
func vaultRefusalTextForAccount(tr *core.Translator, token map[string]any, provider, account string, loc *time.Location) string {
	refusedAt, ok := token["refuse_le"].(string)
	if !ok || refusedAt == "" {
		return ""
	}
	at, err := core.ParseUTC(refusedAt)
	if err != nil {
		return ""
	}
	target := "--connector " + provider
	if account != "" {
		target = "--account " + account
	}
	return tr.M("msg.coffre.connection_refused",
		core.StringParam("le", core.LocalISO(at, loc)),
		core.StringParam("cible", target))
}

// appSettings reads the app secret of a provider as upper-case string settings, never a value shown.
func (d *DB) appSettings(ctx context.Context, provider string) (map[string]string, bool, error) {
	return d.appSettingsForAccount(ctx, provider, "")
}

// appSettingsForAccount reads the app secret of one vault account as upper-case string settings.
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

// appRights is the settings-based rights reading (imap, sms_gateway, whatsapp, gmessages).
func (d *DB) appRights(ctx context.Context, provider string, tr *core.Translator) (ConnectorRights, bool) {
	settings, present, err := d.appSettings(ctx, provider)
	if err != nil {
		return rightsUnreadable(tr, fmt.Sprintf("%T", err))
	}
	fail := func(text string) (ConnectorRights, bool) {
		valid := false
		return ConnectorRights{Valid: &valid, Scopes: []string{}, Err: &text}, false
	}
	direct := present && strings.ToLower(strings.TrimSpace(settings["ENVOI"])) == "direct"
	switch provider {
	case "imap":
		if !present {
			return fail(tr.M("msg.imap_auth.env_file_missing"))
		}
		if settings["IMAP_HOST"] == "" || settings["IMAP_USER"] == "" || settings["IMAP_PASSWORD"] == "" {
			return fail(tr.M("msg.imap_auth.required_settings"))
		}
		for _, key := range []string{"IMAP_PORT", "SMTP_PORT"} {
			if raw := strings.TrimSpace(settings[key]); raw != "" {
				if _, perr := strconv.Atoi(raw); perr != nil {
					return fail(tr.T("msg.imap_auth.invalid_port"))
				}
			}
		}
		scopes := []string{"imap:read", "imap:drafts"}
		if direct {
			scopes = append(scopes, "smtp:send")
		}
		valid := true
		return ConnectorRights{Valid: &valid, Scopes: scopes}, false
	case "sms_gateway":
		required := []string{"SMS_GATEWAY_URL", "SMS_GATEWAY_USER", "SMS_GATEWAY_PASSWORD"}
		missing := missingSettings(settings, present, required)
		if len(missing) > 0 {
			return fail(tr.M("msg.sms_gateway.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))))
		}
		scopes := []string{"sms:read"}
		if direct {
			scopes = append(scopes, "sms:send")
		}
		valid := true
		return ConnectorRights{Valid: &valid, Scopes: scopes}, false
	case "whatsapp":
		if !present || strings.TrimSpace(settings["WHATSAPP_URL"]) == "" {
			return fail(tr.M("msg.whatsapp.settings_missing", core.StringParam("cles", "WHATSAPP_URL")))
		}
		scopes := []string{"whatsapp:read"}
		if direct {
			scopes = append(scopes, "whatsapp:send")
		}
		valid := true
		return ConnectorRights{Valid: &valid, Scopes: scopes}, false
	case "gmessages":
		required := []string{"GMESSAGES_URL", "GMESSAGES_TOKEN"}
		missing := missingSettings(settings, present, required)
		if len(missing) > 0 {
			return fail(tr.M("msg.gmessages.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))))
		}
		scopes := []string{"gmessages:read"}
		if direct {
			scopes = append(scopes, "gmessages:send")
		}
		valid := true
		return ConnectorRights{Valid: &valid, Scopes: scopes}, false
	default:
		return rightsUnreadable(tr, "ErreurUsage")
	}
}

// missingSettings lists the required keys absent or blank (all of them when no settings are stored).
func missingSettings(settings map[string]string, present bool, required []string) []string {
	missing := []string{}
	for _, key := range required {
		if !present || strings.TrimSpace(settings[key]) == "" {
			missing = append(missing, key)
		}
	}
	return missing
}

// ConnectorRights reads the rights of one built-in connector from the vault, with no network call.
// The second result is true when the rights are unreadable at all (the caller warns, as `state` does).
func (d *DB) ConnectorRights(ctx context.Context, provider string, now time.Time, tr *core.Translator, loc *time.Location) (ConnectorRights, bool) {
	switch provider {
	case "demo":
		valid := true
		return ConnectorRights{Valid: &valid, Scopes: []string{}}, false
	case "m365", "gmail":
		return d.tokenRights(ctx, provider, now, tr, loc)
	case "imap", "sms_gateway", "whatsapp", "gmessages":
		return d.appRights(ctx, provider, tr)
	default:
		return rightsUnreadable(tr, "ErreurUsage")
	}
}
