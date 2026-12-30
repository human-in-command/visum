// Slack connector settings loaded from the SQLite vault.
package slack

import (
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	Name          = "slack"
	Label         = "Slack"
	RefPrefix     = "sl"
	MaxTextRunes  = 4000
	DefaultAPIURL = "https://slack.com/api"
)

const (
	settingToken    = "SLACK_TOKEN"
	settingURL      = "SLACK_API_URL"
	settingSendMode = "ENVOI"
	directSendValue = "direct"
)

const redactedSettings = "slack.settings([redacted])"

type settings struct {
	baseURL    string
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

	token := strings.TrimSpace(normalized[settingToken])
	if token == "" {
		return settings{}, &core.ConnectorError{
			Code: core.CodeAuthRequired,
			Reason: tr.M("msg.slack.settings_missing",
				core.StringParam("cles", settingToken)),
		}
	}

	rawURL := strings.TrimSpace(normalized[settingURL])
	if rawURL == "" {
		rawURL = DefaultAPIURL
	}
	parsedURL, err := checkSlackURL(rawURL, tr)
	if err != nil {
		return settings{}, &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Reason: tr.M("msg.slack.invalid_url"),
		}
	}

	return settings{
		baseURL:    strings.TrimRight(parsedURL.String(), "/"),
		credential: connectors.BearerCredential(token),
		directSend: strings.EqualFold(strings.TrimSpace(normalized[settingSendMode]), directSendValue),
	}, nil
}

func checkSlackURL(raw string, tr *core.Translator) (*url.URL, error) {
	cleaned := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := connectors.CheckURL(cleaned, tr)
	if err != nil {
		return nil, err
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, &core.ConnectorError{
			Code:   core.CodeAuthRequired,
			Reason: tr.M("msg.slack.invalid_url"),
		}
	}
	return parsed, nil
}
