// An unreadable legacy file is worth "not connected", never a trace, and never a value in an error.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"encoding/json"
	"os"
)

type LegacyFile struct {
	Provider string
	Account  string
	Nature   string
	Path     string
	Upper    bool
}

// nil when the file is absent or unreadable. The error names no content: the caller treats every failure as
// "nothing to take in".
func readLegacyFile(f LegacyFile) (map[string]any, error) {
	data, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, err
	}
	if f.Nature == "jeton" {
		var value map[string]any
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, err
		}
		return value, nil
	}
	env := ReadEnvText(string(data), f.Upper)
	out := make(map[string]any, len(env))
	for k, v := range env {
		out[k] = v
	}
	return out, nil
}
