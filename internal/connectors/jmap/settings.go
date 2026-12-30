// JMAP (RFC 8620/8621) connector settings loaded from the SQLite vault.
package jmap

import (
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	Name              = "jmap"
	Label             = "JMAP (Fastmail)"
	RefPrefix         = "jmap"
	defaultSessionURL = "https://api.fastmail.com/jmap/session"
)

const (
	settingToken      = "JMAP_TOKEN"
	settingSessionURL = "JMAP_SESSION_URL"
	settingFromEmail  = "FROM_EMAIL"
	settingSend       = "ENVOI"
)

const redactedSettings = "jmap.settings([redacted])"

type settings struct {
	token      string
	credential connectors.Credential
	sessionURL string
	fromEmail  string
	directSend bool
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
	token := strings.TrimSpace(normalized[settingToken])
	if token == "" {
		return settings{}, &core.ConnectorError{
			Code: core.CodeAuthRequired,
			Reason: tr.M("msg.jmap.settings_missing",
				core.StringParam("cles", settingToken)),
		}
	}
	rawURL := strings.TrimSpace(normalized[settingSessionURL])
	if rawURL == "" {
		rawURL = defaultSessionURL
	}
	parsedURL, err := checkJMAPURL(rawURL, tr)
	if err != nil {
		return settings{}, &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Reason: tr.M("msg.jmap.invalid_session_url"),
		}
	}
	fromEmail := ""
	if rawFrom := strings.TrimSpace(normalized[settingFromEmail]); rawFrom != "" {
		addr, ok := core.NormalizeMailAddress(rawFrom)
		if !ok || isWildcardAddress(addr) {
			return settings{}, &core.ConnectorError{
				Code:   core.CodeAuthRequired,
				Reason: tr.T("msg.connecteurs.unreadable_address", core.StringParam("address", core.PythonRepr(rawFrom))),
			}
		}
		fromEmail = addr
	}
	return settings{
		token:      token,
		credential: connectors.BearerCredential(token),
		sessionURL: parsedURL.String(),
		fromEmail:  fromEmail,
		directSend: strings.EqualFold(strings.TrimSpace(normalized[settingSend]), "direct"),
	}, nil
}

func checkJMAPURL(raw string, tr *core.Translator) (*url.URL, error) {
	parsed, err := connectors.CheckURL(raw, tr)
	if err != nil {
		return nil, err
	}
	if parsed.Scheme == "https" || isLoopbackHost(parsed.Hostname()) {
		return parsed, nil
	}
	return nil, &core.ConnectorError{
		Code:   core.CodeAuthRequired,
		Reason: tr.M("msg.jmap.invalid_session_url"),
	}
}

func isLoopbackHost(host string) bool {
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if name == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(name)
	if err != nil {
		return false
	}
	return addr.IsLoopback()
}
