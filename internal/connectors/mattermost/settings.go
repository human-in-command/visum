// Mattermost connector settings loaded from the SQLite vault.
package mattermost

import (
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	Name         = "mattermost"
	Label        = "Mattermost"
	RefPrefix    = "mm"
	MaxTextRunes = 4000
)

const (
	settingURL      = "MATTERMOST_URL"
	settingToken    = "MATTERMOST_TOKEN"
	settingSendMode = "ENVOI"
	directSendValue = "direct"
)

const redactedSettings = "mattermost.settings([redacted])"

type settings struct {
	baseURL    string
	token      string
	credential connectors.Credential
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

	rawURL := strings.TrimSpace(normalized[settingURL])
	token := strings.TrimSpace(normalized[settingToken])
	var missing []string
	if rawURL == "" {
		missing = append(missing, settingURL)
	}
	if token == "" {
		missing = append(missing, settingToken)
	}
	if len(missing) > 0 {
		return settings{}, &core.ConnectorError{
			Code: core.CodeAuthRequired,
			Reason: tr.M("msg.mattermost.settings_missing",
				core.StringParam("cles", strings.Join(missing, ", "))),
		}
	}

	parsedURL, err := checkMattermostURL(rawURL, tr)
	if err != nil {
		return settings{}, &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Reason: tr.M("msg.mattermost.invalid_url"),
		}
	}

	return settings{
		baseURL:    strings.TrimRight(parsedURL.String(), "/"),
		token:      token,
		credential: connectors.BearerCredential(token),
		directSend: strings.EqualFold(strings.TrimSpace(normalized[settingSendMode]), directSendValue),
	}, nil
}

func checkMattermostURL(raw string, tr *core.Translator) (*url.URL, error) {
	cleaned := strings.TrimRight(strings.TrimSpace(raw), "/")
	if strings.HasSuffix(strings.ToLower(cleaned), "/api/v4") {
		cleaned = strings.TrimRight(cleaned[:len(cleaned)-len("/api/v4")], "/")
	}
	parsed, err := connectors.CheckURL(cleaned, tr)
	if err != nil {
		return nil, err
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Reason: tr.M("msg.mattermost.invalid_url"),
		}
	}
	return parsed, nil
}
