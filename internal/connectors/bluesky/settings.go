// Bluesky connector settings loaded from the SQLite vault.
package bluesky

import (
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	Name            = "bluesky"
	Label           = "Bluesky"
	RefPrefix       = "bsky"
	MaxTextRunes    = 1000
	MaxTextBytes    = 10000
	DefaultPDSURL   = "https://bsky.social"
	ChatProxyHeader = "Atproto-Proxy"
	ChatProxyValue  = "did:web:api.bsky.chat#bsky_chat"
)

const (
	settingHandle      = "BLUESKY_HANDLE"
	settingAppPassword = "BLUESKY_APP_PASSWORD"
	settingPDSURL      = "BLUESKY_PDS_URL"
	settingSendMode    = "ENVOI"
	directSendValue    = "direct"
)

const redactedSettings = "bluesky.settings([redacted])"

type settings struct {
	handle      string
	appPassword string
	pdsURL      string
	directSend  bool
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

	handle := strings.TrimSpace(normalized[settingHandle])
	appPassword := strings.TrimSpace(normalized[settingAppPassword])
	var missing []string
	if handle == "" {
		missing = append(missing, settingHandle)
	}
	if appPassword == "" {
		missing = append(missing, settingAppPassword)
	}
	if len(missing) > 0 {
		return settings{}, &core.ConnectorError{
			Code: core.CodeAuthRequired,
			Reason: tr.M("msg.bluesky.settings_missing",
				core.StringParam("cles", strings.Join(missing, ", "))),
		}
	}

	rawPDS := strings.TrimSpace(normalized[settingPDSURL])
	if rawPDS == "" {
		rawPDS = DefaultPDSURL
	}
	parsedURL, err := checkPDSURL(rawPDS, tr)
	if err != nil {
		return settings{}, &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Reason: tr.M("msg.bluesky.invalid_url"),
		}
	}

	return settings{
		handle:      handle,
		appPassword: appPassword,
		pdsURL:      strings.TrimRight(parsedURL.String(), "/"),
		directSend:  strings.EqualFold(strings.TrimSpace(normalized[settingSendMode]), directSendValue),
	}, nil
}

func checkPDSURL(raw string, tr *core.Translator) (*url.URL, error) {
	cleaned := strings.TrimRight(strings.TrimSpace(raw), "/")
	if strings.HasSuffix(strings.ToLower(cleaned), "/xrpc") {
		cleaned = strings.TrimRight(cleaned[:len(cleaned)-len("/xrpc")], "/")
	}
	parsed, err := connectors.CheckURL(cleaned, tr)
	if err != nil {
		return nil, err
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Reason: tr.M("msg.bluesky.invalid_url"),
		}
	}
	return parsed, nil
}
