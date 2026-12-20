// Package m365 implements the Microsoft 365 connector adapter over the Graph REST API (`assistant/connecteurs/m365/`).
//
// The application is a public client: it has a tenant and a client id, and no secret. The token of the owner is kept
// by the store behind core.TokenStore, and nothing here writes it anywhere else. Nothing here dials either: every
// request goes through the transport of the environment.
package m365

import (
	"fmt"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// The identity of the connector, as it is stored and as messages name the system behind it.
const (
	Name  = "m365"
	Label = "Graph"
)

// The settings of the application (`auth.CLES_APP`).
const (
	settingTenant = "TENANT_ID"
	settingClient = "CLIENT_ID"
)

const redactedSettings = "m365.settings([redacted])"

// settings names the application the owner signed in to.
type settings struct {
	tenant string
	client string
}

// String redacts the settings: they name the organization of the owner.
func (settings) String() string { return redactedSettings }

// GoString redacts the settings under %#v.
func (settings) GoString() string { return redactedSettings }

// Format redacts the settings under every verb.
func (settings) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, redactedSettings) }

// MarshalText redacts the settings in structured encoding.
func (settings) MarshalText() ([]byte, error) { return []byte(redactedSettings), nil }

// loadSettings reads the settings of the application. They serve only to renew a token: a connection whose token is
// still valid reads without them, as in Python, so a missing one is told then and not when the connector opens.
func loadSettings(environment connectors.Environment) (settings, error) {
	stored, err := connectors.LoadSettings(environment.Secrets, Name)
	if err != nil {
		return settings{}, err
	}
	if stored.Len() == 0 {
		return settings{}, authFailure(environment.Translator.M("msg.m365_auth.config_missing"))
	}
	values := map[string]string{}
	for _, name := range []string{settingTenant, settingClient} {
		value, _ := stored.Get(name)
		if values[name] = strings.TrimSpace(value); values[name] == "" {
			return settings{}, authFailure(environment.Translator.M("msg.m365_auth.setting_missing",
				core.StringParam("key", name)))
		}
	}
	return settings{tenant: values[settingTenant], client: values[settingClient]}, nil
}

// authFailure is a connection only the owner can restore.
func authFailure(reason string) *core.ConnectorError {
	return &core.ConnectorError{Code: core.CodeAuthRequired, Reason: reason}
}
