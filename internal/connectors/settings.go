// The stored settings of a connector, read through the secret port of the core: an adapter never knows that a database
// holds them. A failure names the settings that are missing, never a value, and never quotes the stored text.

package connectors

import (
	"encoding/json"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// LoadSettings reads the settings of a connector (host, application id, password…) and checks that the required ones
// are there. The store gives one flat JSON object; a number or a boolean is read as its text. The map it answers
// redacts every value when it is printed.
func LoadSettings(secrets core.SecretStore, connector string, required ...string) (core.SecretMap, error) {
	if secrets == nil {
		return core.SecretMap{}, settingsFailure(core.CodeExternal, connector, "no secret store was given")
	}
	text, found, err := secrets.Get(connector)
	if err != nil {
		return core.SecretMap{}, settingsFailure(core.CodeExternal, connector, "the secret store could not be read")
	}
	values := map[string]string{}
	if found {
		if values, err = flatSettings(text); err != nil {
			return core.SecretMap{}, settingsFailure(core.CodeAuthRequired, connector,
				"the stored settings are unreadable: store them again with `visum connection --settings`")
		}
	}
	missing := []string{}
	for _, name := range required {
		if strings.TrimSpace(values[name]) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return core.SecretMap{}, settingsFailure(core.CodeAuthRequired, connector,
			"missing settings "+strings.Join(missing, ", ")+": store them with `visum connection --settings`")
	}
	return core.NewSecretMap(values), nil
}

// flatSettings reads a flat JSON object. A null is an absent setting; a nested value is refused.
func flatSettings(text string) (map[string]string, error) {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil, err
	}
	values := make(map[string]string, len(raw))
	for name, encoded := range raw {
		literal := string(encoded)
		switch literal[0] {
		case 'n':
		case '"':
			var value string
			if err := json.Unmarshal(encoded, &value); err != nil {
				return nil, err
			}
			values[name] = value
		case '{', '[':
			return nil, &json.UnsupportedValueError{Str: name}
		default:
			values[name] = literal
		}
	}
	return values, nil
}

func settingsFailure(code, connector, what string) error {
	return &core.ConnectorError{Code: code, Reason: "connector “" + connector + "”: " + what}
}
