// The `visum setting` service (ported from `assistant/services_reglages.py`): the logic of
// `setting list|set|reset` — which setting and which space a command names, the value normalized and
// written through the store port, and the lines shown back. The store is a port (ADR 0002): this file
// runs no SQL; the store layer implements it, and a transaction is its business.

package core

import (
	"fmt"
	"sort"
	"strings"
)

// SettingStore is the persistence port of the `reglage` table as the setting service needs it: the rows
// of the set values, and the write and the drop of one. An implementation wraps them in a transaction.
type SettingStore interface {
	// SettingRows answers every row (key, value) of the reglage table whose key starts with the
	// setting prefix.
	SettingRows() (map[string]string, error)
	// PutSetting writes a set value; by says who asked (recorded in the history).
	PutSetting(key, value, by string) error
	// DeleteSetting drops a set value, and reports whether it was there; by says who asked (recorded
	// in the history).
	DeleteSetting(key, by string) (bool, error)
}

// SetValues reads the values set with `setting set` out of the store (`poses`).
func SetValues(store SettingStore) (map[SettingSpot]string, error) {
	rows, err := store.SettingRows()
	if err != nil {
		return nil, fmt.Errorf("read the set values: %w", err)
	}
	return SettingsFromKeys(rows), nil
}

// SettingTarget is what a command names: a setting of the closed list, and the space it is set for
// ("" = the general value). The validation is `_visee`: an unknown name, a space on a setting that has
// none, and a space the configuration does not declare, are refused.
func SettingTarget(f *INIFile, name, space string) (*Setting, string, error) {
	s, known := SettingByName(name)
	if !known {
		return nil, "", fmt.Errorf("unknown setting %q (known: %s)", name, settingNames())
	}
	if space != "" {
		if len(s.SpaceKeys) == 0 {
			return nil, "", fmt.Errorf("setting %s cannot be set for one space", s.Name)
		}
		declared := DeclaredSpaces(f)
		if !containsString(declared, space) {
			shown := strings.Join(declared, ", ")
			if shown == "" {
				shown = "-"
			}
			return nil, "", fmt.Errorf("unknown space %q (spaces: %s)", space, shown)
		}
	}
	return s, space, nil
}

// settingNames lists the closed list, comma-separated, for refusal messages.
func settingNames() string {
	names := make([]string, len(Settings))
	for i := range Settings {
		names[i] = Settings[i].Name
	}
	return strings.Join(names, ", ")
}

// ListSettings is `setting list`: every line of the closed list, the value, its default and where the
// value comes from (`cmd_lister`). One setting only (name not empty) is filtered to it.
func ListSettings(store SettingStore, f *INIFile, name string) ([]SettingLine, error) {
	set, err := SetValues(store)
	if err != nil {
		return nil, err
	}
	lines := SettingLines(f, set)
	if name == "" {
		return lines, nil
	}
	out := []SettingLine{}
	for _, line := range lines {
		if line.Setting.Name == name {
			out = append(out, line)
		}
	}
	return out, nil
}

// SetSetting is `setting set` (`cmd_poser`): the value is normalized and checked before anything is
// written — an invalid value is refused with no write at all. By says who asked.
func SetSetting(store SettingStore, f *INIFile, name, value, space, by string) ([]SettingLine, error) {
	s, space, err := SettingTarget(f, name, space)
	if err != nil {
		return nil, err
	}
	parsed, err := AnalyzeSetting(s, value)
	if err != nil {
		return nil, fmt.Errorf("setting %s: %q is not accepted (%s)", s.Name, value, err.Error())
	}
	if err := store.PutSetting(SettingKey(s.Name, space), parsed, by); err != nil {
		return nil, fmt.Errorf("write the value: %w", err)
	}
	return ListSettings(store, f, s.Name)
}

// ResetSetting is `setting reset` (`cmd_reinitialiser`): drop a value set with `setting set`, back to
// `assistant.ini` or the default. By says who asked.
func ResetSetting(store SettingStore, f *INIFile, name, space, by string) error {
	s, space, err := SettingTarget(f, name, space)
	if err != nil {
		return err
	}
	_, err = store.DeleteSetting(SettingKey(s.Name, space), by)
	if err != nil {
		return fmt.Errorf("drop the value: %w", err)
	}
	return nil
}

// SortedSpots lists the spots of a set-value map, sorted by name then space, for deterministic
// renderings and tests.
func SortedSpots(set map[SettingSpot]string) []SettingSpot {
	out := make([]SettingSpot, 0, len(set))
	for spot := range set {
		out = append(out, spot)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Space < out[j].Space
	})
	return out
}
