// CalDAV (RFC 4791) connector settings loaded from the SQLite vault.
package caldav

import (
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	Name      = "caldav"
	Label     = "CalDAV"
	RefPrefix = "caldav"
)

const (
	settingURL       = "CALDAV_URL"
	settingUser      = "CALDAV_USER"
	settingPassword  = "CALDAV_PASSWORD"
	settingEmail     = "CALDAV_EMAIL"
	settingCalendars = "CALDAV_CALENDARS"
	settingSend      = "ENVOI"
)

const redactedSettings = "caldav.settings([redacted])"

type settings struct {
	baseURL          string
	user             string
	password         string
	credential       connectors.Credential
	ownerEmail       string
	defaultCalendars string
	directSend       bool
}

func (settings) String() string { return redactedSettings }

func (settings) GoString() string { return redactedSettings }

func (settings) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, redactedSettings) }

func (settings) MarshalText() ([]byte, error) { return []byte(redactedSettings), nil }

func loadSettings(env connectors.Environment) (settings, error) {
	tr := env.Translator
	raw, err := connectors.LoadSettings(env.Secrets, Name)
	if err != nil {
		return settings{}, err
	}
	normalized := make(map[string]string, raw.Len())
	for _, key := range raw.Names() {
		value, _ := raw.Get(key)
		normalized[strings.ToUpper(strings.TrimSpace(key))] = value
	}

	rawURL := strings.TrimSpace(normalized[settingURL])
	user := strings.TrimSpace(normalized[settingUser])
	password := strings.TrimSpace(normalized[settingPassword])
	var missing []string
	if rawURL == "" {
		missing = append(missing, settingURL)
	}
	if user == "" {
		missing = append(missing, settingUser)
	}
	if password == "" {
		missing = append(missing, settingPassword)
	}
	if len(missing) > 0 {
		return settings{}, &core.ConnectorError{
			Code: core.CodeAuthRequired,
			Reason: tr.M("msg.caldav.settings_missing",
				core.StringParam("cles", strings.Join(missing, ", "))),
		}
	}

	parsedURL, err := checkCalDAVURL(rawURL, tr)
	if err != nil {
		return settings{}, &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Reason: tr.M("msg.caldav.invalid_url"),
		}
	}

	ownerEmail, err := resolveOwnerEmail(normalized[settingEmail], user, tr)
	if err != nil {
		return settings{}, err
	}

	return settings{
		baseURL:          parsedURL.String(),
		user:             user,
		password:         password,
		credential:       connectors.BasicCredential(user, password),
		ownerEmail:       ownerEmail,
		defaultCalendars: strings.TrimSpace(normalized[settingCalendars]),
		directSend:       strings.EqualFold(strings.TrimSpace(normalized[settingSend]), "direct"),
	}, nil
}

func resolveOwnerEmail(rawEmail, user string, tr *core.Translator) (string, error) {
	trimmed := strings.TrimSpace(rawEmail)
	if trimmed != "" {
		addr, ok := core.NormalizeMailAddress(trimmed)
		if !ok {
			return "", &core.ConnectorError{
				Code:   core.CodeAuthRequired,
				Reason: tr.T("msg.connecteurs.unreadable_address", core.StringParam("address", core.PythonRepr(trimmed))),
			}
		}
		return addr, nil
	}
	if addr, ok := core.NormalizeMailAddress(user); ok {
		return addr, nil
	}
	return "", nil
}

func checkCalDAVURL(raw string, tr *core.Translator) (*url.URL, error) {
	return connectors.CheckURL(raw, tr)
}
