// Reading the legacy credential files the vault takes in at opening (the file half of
// `assistant/coffre.py`): an old token.json holds the token bundle as JSON, an old app.env holds
// KEY=VALUE settings. Reading is the only thing this file does: whether a file is poured into the
// vault, and where it is renamed, is decided by vault.go. An unreadable file is worth "not
// connected", never a trace, and never a value in an error.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"encoding/json"
	"os"
)

// LegacyFile is one legacy credential location, in the order the import walks them
// (coffre.fichiers_anciens): the provider and account it belongs to, the nature of its content, its
// path, and whether its keys are upper-cased the way the imap settings were.
type LegacyFile struct {
	Provider string
	Account  string
	Nature   string
	Path     string
	Upper    bool
}

// readLegacyFile answers the value a legacy file carries, nil when it is absent or unreadable
// (coffre.lire_fichier_ancien). A token file is JSON, a settings file is KEY=VALUE. The error names no
// content: the caller treats every failure as "nothing to take in".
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
