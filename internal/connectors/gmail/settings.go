// Package gmail implements the Google Gmail and Calendar connector adapter over the Google REST APIs
// (`assistant/connecteurs/gmail/`).
//
// The settings and OAuth token of the owner are kept by the stores behind core.SecretStore and core.TokenStore, and
// nothing here writes them anywhere else. Every request goes through the transport of the environment.
package gmail

import (
	"fmt"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// The identity of the connector, as it is stored and as messages name the system behind it.
const (
	Name  = "gmail"
	Label = "Gmail"
)

// The settings of the Gmail OAuth desktop application (`auth.py`).
const (
	settingClientID     = "CLIENT_ID"
	settingClientSecret = "CLIENT_SECRET"
	settingSendMode     = "ENVOI" //nolint:misspell // setting name shared with Python
	directSendValue     = "direct"
)

const redactedSettings = "gmail.settings([redacted])"

// settings names the Google OAuth client and send mode configured for the owner.
type settings struct {
	clientID     string
	clientSecret string
	directSend   bool
}

// String redacts the settings: they carry the OAuth client credentials.
func (settings) String() string { return redactedSettings }

// GoString redacts the settings under %#v.
func (settings) GoString() string { return redactedSettings }

// Format redacts the settings under every verb.
func (settings) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, redactedSettings) }

// MarshalText redacts the settings in structured encoding.
func (settings) MarshalText() ([]byte, error) { return []byte(redactedSettings), nil }

// loadSettings reads the required OAuth application settings for token renewal.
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

// isDirectSend reports whether ENVOI=direct is set; missing or unrecognized settings default to draft-only mode.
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

// authFailure is a connection only the owner can restore.
func authFailure(reason string) *core.ConnectorError {
	return &core.ConnectorError{Code: core.CodeAuthRequired, Reason: reason}
}
