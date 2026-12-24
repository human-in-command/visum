// The owner's token stays in the store behind core.TokenStore: nothing here writes it elsewhere.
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

const (
	settingTenant = "TENANT_ID"
	settingClient = "CLIENT_ID"
)

const redactedSettings = "m365.settings([redacted])"

type settings struct {
	tenant string
	client string
}

// String redacts the settings: they name the organization of the owner.
func (settings) String() string { return redactedSettings }

func (settings) GoString() string { return redactedSettings }

func (settings) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, redactedSettings) }

func (settings) MarshalText() ([]byte, error) { return []byte(redactedSettings), nil }

// They serve only to renew a token: a missing one is told when renewing, not when opening.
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

func authFailure(reason string) *core.ConnectorError {
	return &core.ConnectorError{Code: core.CodeAuthRequired, Reason: reason}
}
