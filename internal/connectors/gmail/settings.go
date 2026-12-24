// Settings and token live in core.SecretStore and core.TokenStore only: nothing here writes them elsewhere.
package gmail

import (
	"fmt"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	Name  = "gmail"
	Label = "Gmail"
)

const (
	settingClientID     = "CLIENT_ID"
	settingClientSecret = "CLIENT_SECRET"
	settingSendMode     = "ENVOI" //nolint:misspell // setting name shared with Python
	directSendValue     = "direct"
)

const redactedSettings = "gmail.settings([redacted])"

type settings struct {
	clientID     string
	clientSecret string
	directSend   bool
}

// String redacts the settings: they carry the OAuth client credentials.
func (settings) String() string { return redactedSettings }

func (settings) GoString() string { return redactedSettings }

func (settings) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, redactedSettings) }

func (settings) MarshalText() ([]byte, error) { return []byte(redactedSettings), nil }

func loadSettings(environment connectors.Environment) (settings, error) {
	stored, err := connectors.LoadSettings(environment.Secrets, Name)
	if err != nil {
		return settings{}, err
	}
	values := map[string]string{}
	for _, key := range []string{settingClientID, settingClientSecret} {
		value, _ := stored.Get(key)
		values[key] = strings.TrimSpace(value)
		if values[key] == "" {
			return settings{}, authFailure(environment.Translator.M("msg.gmail_auth.env_missing",
				core.StringParam("key", key)))
		}
	}
	sendMode, _ := stored.Get(settingSendMode)
	return settings{
		clientID:     values[settingClientID],
		clientSecret: values[settingClientSecret],
		directSend:   strings.EqualFold(strings.TrimSpace(sendMode), directSendValue),
	}, nil
}

// Missing or unknown settings mean draft-only: the safe default.
func isDirectSend(environment connectors.Environment) (bool, error) {
	if environment.Secrets == nil {
		return false, nil
	}
	stored, err := connectors.LoadSettings(environment.Secrets, Name)
	if err != nil {
		return false, err
	}
	sendMode, _ := stored.Get(settingSendMode)
	return strings.EqualFold(strings.TrimSpace(sendMode), directSendValue), nil
}

func authFailure(reason string) *core.ConnectorError {
	return &core.ConnectorError{Code: core.CodeAuthRequired, Reason: reason}
}
